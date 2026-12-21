//go:build !connection_limits

package connection

// Independent edition oracle for the serving v3 labels.
const (
	testServiceContextDomain       = "ardents-service-context-v3\x00"
	testAttachmentContextDomain    = "ardents-attachment-context-v3\x00"
	testInitiatorBindingDomain     = "ardents-initiator-binding-v3\x00"
	testContinuityKeyDomain        = "ardents-service-connection-continuity-key-v3\x00"
	testContinuityExporterDomain   = "ardents-service-connection-exporter-v3\x00"
	testContinuityCommitmentDomain = "ardents-service-connection-continuity-commitment-v3\x00"
	testExporterLabel              = "EXPORTER-ardents-service-connection-v3"
	testConnectionPrefix           = "ardents-service-connection-v3\x00"
)
