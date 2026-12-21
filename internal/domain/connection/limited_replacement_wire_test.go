//go:build connection_limits

package connection

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func TestLimitedV4InitiatorBindingOracle(t *testing.T) {
	const domain = "ardents-initiator-binding-v4\x00"
	if initiatorBindingDomain != domain || !strings.HasSuffix(initiatorBindingDomain, "\x00") ||
		strings.Contains(initiatorBindingDomain[:len(initiatorBindingDomain)-1], "\x00") {
		t.Fatalf("v4 initiator binding domain differs: %q", initiatorBindingDomain)
	}
	salt, localContext := [32]byte{1, 2, 3}, [32]byte{4, 5, 6}
	wantTranscript := append([]byte(domain), salt[:]...)
	wantTranscript = append(wantTranscript, localContext[:]...)
	want := sha256.Sum256(wantTranscript)
	if got := deriveInitiatorBinding(salt, localContext); got != want {
		t.Fatal("v4 initiator binding transcript differs from the independent literal")
	}
}

func limitedTLSSecrets(t *testing.T, conn netConn) (key, exporter [32]byte, binding *wire.TLSBinding) {
	t.Helper()
	tlsConn, ok := conn.(*tls.Conn)
	if !ok {
		t.Fatal("transport is not a TLS connection")
	}
	context := [32]byte{0x5c}
	var err error
	binding, err = wire.BindTLS(tlsConn, context)
	limitedOK(t, err)
	key, exporter = binding.Secrets()
	if key == [32]byte{} || exporter == [32]byte{} {
		t.Fatal("TLS binding returned empty secrets")
	}
	return key, exporter, binding
}

type netConn interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
}

func TestLimitedV4TLSInitialAndReplacementActors(t *testing.T) {
	session := startLimitedActorSession(t, wire.RoleInitiator, "tls", 1<<20)
	originalKey, originalExporter, _ := limitedTLSSecrets(t, session.connA)
	keyB1, exporterB1, _ := limitedTLSSecrets(t, session.connB)
	if originalKey != keyB1 || originalExporter != exporterB1 {
		t.Fatal("opposite initial TLS transcripts differ")
	}
	logical := [32]byte{0x77}
	initialInitiator, err := wire.NewContinuity(originalKey, wire.RoleInitiator, 1, 0, 0, 0, logical, originalExporter)
	limitedOK(t, err)
	initialPublisher, err := wire.NewContinuity(originalKey, wire.RolePublisher, 1, 0, 0, 0, logical, originalExporter)
	limitedOK(t, err)
	limitedOK(t, wire.VerifyContinuity(originalKey, initialInitiator, wire.RoleInitiator, 1, logical, exporterB1))
	limitedOK(t, wire.VerifyContinuity(originalKey, initialPublisher, wire.RolePublisher, 1, logical, originalExporter))
	if err := wire.VerifyContinuity(originalKey, initialInitiator, wire.RoleInitiator, 1, logical, [32]byte{9}); err == nil {
		t.Fatal("foreign initial TLS exporter accepted")
	}
	// The initial installation itself runs over real TLS record actors.
	limitedWriteAll(t, session.a, []byte("abc"))
	limitedWriteAll(t, session.b, []byte("xy"))
	limitedReadAll(t, session.a, []byte("xy"))
	limitedReadAll(t, session.b, []byte("abc"))
	limitedWait(t, "initial replay positions settled", func() bool {
		oa, ob := limitedOffsets(session.a), limitedOffsets(session.b)
		return oa == (transfer.ReplayOffsets{SendBase: 3, SendEnd: 3, ReceiveNext: 2}) &&
			ob == (transfer.ReplayOffsets{SendBase: 2, SendEnd: 2, ReceiveNext: 3})
	})
	// Expected initial reports were already emitted as ordinary v4 ACKs and
	// the actors accepted the opposite initial report before Application data.
	if limitedGeneration(session.a) != 1 || limitedGeneration(session.b) != 1 {
		t.Fatal("initial generation differs")
	}

	// Transport loss detaches both limited streams only after the old actors
	// return and each record ticket is released.
	session.closeRaw()
	oldA, oldB := session.actorsA, session.actorsB
	doneA, doneB := make(chan struct{}), make(chan struct{})
	go func() { _ = oldA.Join(); close(doneA) }()
	go func() { _ = oldB.Join(); close(doneB) }()
	select {
	case <-doneA:
	case <-time.After(20 * time.Second):
		t.Fatal("old Reader actors did not return")
	}
	select {
	case <-doneB:
	case <-time.After(20 * time.Second):
		t.Fatal("old Publisher actors did not return")
	}
	session.cancelA()
	session.cancelB()
	if !limitedDetached(session.a) {
		limitedOK(t, session.a.Detach(1))
	}
	if !limitedDetached(session.b) {
		limitedOK(t, session.b.Detach(1))
	}
	if limitedOffsets(session.a) != (transfer.ReplayOffsets{SendBase: 3, SendEnd: 3, ReceiveNext: 2}) ||
		limitedOffsets(session.b) != (transfer.ReplayOffsets{SendBase: 2, SendEnd: 2, ReceiveNext: 3}) {
		t.Fatal("failed Attachment changed replay or retained bytes")
	}

	ticketA, offsetsA, err := session.a.BeginReplacement(0)
	limitedOK(t, err)
	ticketB, offsetsB, err := session.b.BeginReplacement(2)
	limitedOK(t, err)
	if offsetsA != (transfer.ReplayOffsets{SendBase: 3, SendEnd: 3, ReceiveNext: 2}) ||
		offsetsB != (transfer.ReplayOffsets{SendBase: 2, SendEnd: 2, ReceiveNext: 3}) {
		t.Fatalf("replacement offsets differ: %+v %+v", offsetsA, offsetsB)
	}

	connA2, connB2, closeRaw2 := limitedPairTransport(t, "tls")
	keyA2, exporter2, bindingA2 := limitedTLSSecrets(t, connA2)
	keyB2, exporterB2, bindingB2 := limitedTLSSecrets(t, connB2)
	if keyA2 != keyB2 || exporter2 != exporterB2 || exporter2 == originalExporter || keyA2 == originalKey {
		t.Fatal("fresh replacement TLS transcript did not change")
	}
	// The original logical key authenticates both replacement Continuities;
	// the fresh TLS key is deliberately not used for either peer record.
	peerForA, err := wire.NewContinuity(originalKey, wire.RolePublisher, 2,
		offsetsB.SendBase, offsetsB.SendEnd, offsetsB.ReceiveNext, logical, exporter2)
	limitedOK(t, err)
	peerForB, err := wire.NewContinuity(originalKey, wire.RoleInitiator, 2,
		offsetsA.SendBase, offsetsA.SendEnd, offsetsA.ReceiveNext, logical, exporter2)
	limitedOK(t, err)
	receiptA, err := wire.VerifyReplacement(bindingA2, originalKey, peerForA, wire.RolePublisher, 2, logical)
	limitedOK(t, err)
	if _, err := receiptA.Consume(bindingA2, wire.RolePublisher, 2, logical, wire.ContinuityCommitment(originalKey)); err != nil {
		t.Fatal(err)
	}
	receiptB, err := wire.VerifyReplacement(bindingB2, originalKey, peerForB, wire.RoleInitiator, 2, logical)
	limitedOK(t, err)
	if _, err := receiptB.Consume(bindingB2, wire.RoleInitiator, 2, logical, wire.ContinuityCommitment(originalKey)); err != nil {
		t.Fatal(err)
	}
	if _, err := wire.VerifyReplacement(bindingA2, keyA2, peerForA, wire.RolePublisher, 2, logical); err == nil {
		t.Fatal("fresh TLS key replaced the original continuity key")
	}
	if _, err := wire.VerifyReplacement(bindingA2, originalKey, peerForA, wire.RolePublisher, 1, logical); err == nil {
		t.Fatal("old generation authenticated on fresh TLS")
	}
	oldExporterPeer, err := wire.NewContinuity(originalKey, wire.RolePublisher, 2,
		offsetsB.SendBase, offsetsB.SendEnd, offsetsB.ReceiveNext, logical, originalExporter)
	limitedOK(t, err)
	if _, err := wire.VerifyReplacement(bindingA2, originalKey, oldExporterPeer, wire.RolePublisher, 2, logical); err == nil {
		t.Fatal("old TLS exporter authenticated replacement")
	}
	limitedOK(t, session.a.CheckReplacement(ticketA, peerForA))
	limitedOK(t, session.b.CheckReplacement(ticketB, peerForB))

	limitedOK(t, session.a.InstallReplacement(ticketA, peerForA, nil))
	ctx2A, cancel2A := context.WithCancel(context.Background())
	newA, err := startLimitedActors(ctx2A, session.a, 2, connA2)
	limitedOK(t, err)
	if tlsConn, ok := connB2.(*tls.Conn); ok {
		if err := tlsConn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	readerAck, err := wire.Read(connB2)
	limitedOK(t, err)
	if tlsConn, ok := connB2.(*tls.Conn); ok {
		if err := tlsConn.SetReadDeadline(time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	if readerAck.Acknowledgement == nil || readerAck.Acknowledgement.Terminal {
		t.Fatalf("replacement installation ACK is not ordinary: %+v", readerAck.Acknowledgement)
	}
	if readerAck.Acknowledgement.AttachmentGeneration != 2 ||
		readerAck.Acknowledgement.Offset != offsetsA.ReceiveNext {
		t.Fatalf("installation ACK R differs from Continuity: %+v", readerAck.Acknowledgement)
	}
	converted, err := limitedRecordForWire(wire.StreamRecord{Acknowledgement: readerAck.Acknowledgement})
	limitedOK(t, err)
	if converted.Report == nil || converted.Report.Retained != offsetsA.ReceiveNext ||
		converted.Report.Limit < converted.Report.Retained {
		t.Fatalf("installation report pair differs: %+v", converted.Report)
	}
	wrong := *converted.Report
	wrong.Retained++
	if err := session.b.InstallReplacement(ticketB, peerForB, &wrong); !errors.Is(err, transfer.ErrIntegrity) {
		t.Fatalf("Publisher accepted installation ACK R differing from Continuity: %v", err)
	}
	if limitedGeneration(session.b) != 1 {
		t.Fatal("failed installation changed generation")
	}
	limitedOK(t, session.b.InstallReplacement(ticketB, peerForB, converted.Report))
	ctx2B, cancel2B := context.WithCancel(context.Background())
	newB, err := startLimitedActors(ctx2B, session.b, 2, connB2)
	limitedOK(t, err)

	// Both directions continue on the new generation through real codec and
	// actors; the new ordinary reports remain bound to generation 2.
	limitedWriteAll(t, session.a, []byte("NEW-A"))
	limitedWriteAll(t, session.b, []byte("NEW-B"))
	limitedReadAll(t, session.a, []byte("NEW-B"))
	limitedReadAll(t, session.b, []byte("NEW-A"))
	limitedOK(t, session.a.CloseInput())
	limitedOK(t, session.b.CloseInput())
	limitedReadEOF(t, session.a)
	limitedReadEOF(t, session.b)
	limitedWait(t, "replacement terminal completion", func() bool {
		return limitedTerminalComplete(session.a) && limitedTerminalComplete(session.b)
	})
	if limitedOffsets(session.a) != (transfer.ReplayOffsets{SendBase: 8, SendEnd: 8, ReceiveNext: 7}) ||
		limitedOffsets(session.b) != (transfer.ReplayOffsets{SendBase: 7, SendEnd: 7, ReceiveNext: 8}) {
		t.Fatalf("replacement offsets differ: %+v %+v", limitedOffsets(session.a), limitedOffsets(session.b))
	}
	// Old generation is no longer admitted after replacement.
	if _, err := session.a.BeginRecord(1); !errors.Is(err, transfer.ErrIntegrity) {
		t.Fatal("old generation record admitted after replacement")
	}

	checkLimitedMemory(t, 2, 0, 0)
	cancel2A()
	cancel2B()
	closeRaw2()
	_ = newA.Join()
	_ = newB.Join()
	if !session.a.Retire() || !session.b.Retire() {
		t.Fatal("replacement stream did not retire")
	}
	checkLimitedMemory(t, 0, 0, 0)
}
