package route

// CarrierPermitted reports the executable Carriers of the selected closed
// release (ADR-0136). Recognizing a historical signed profile does not grant
// transport admission. This predicate never changes a profile or selects a
// fallback.
func CarrierPermitted(profile string) bool {
	return profile == "ardents-carrier-tcp-tls-v2" || profile == "ardents-carrier-quic-v2"
}
