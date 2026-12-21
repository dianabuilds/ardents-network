//go:build connection_limits

package connection

// Independent edition oracle for the isolated v4 labels.
const (
	testServiceContextDomain       = "ardents-service-context-v4\x00"
	testAttachmentContextDomain    = "ardents-attachment-context-v4\x00"
	testInitiatorBindingDomain     = "ardents-initiator-binding-v4\x00"
	testContinuityKeyDomain        = "ardents-service-connection-continuity-key-v4\x00"
	testContinuityExporterDomain   = "ardents-service-connection-exporter-v4\x00"
	testContinuityCommitmentDomain = "ardents-service-connection-continuity-commitment-v4\x00"
	testExporterLabel              = "EXPORTER-ardents-service-connection-v4"
	testConnectionPrefix           = "ardents-service-connection-v4\x00"
)
