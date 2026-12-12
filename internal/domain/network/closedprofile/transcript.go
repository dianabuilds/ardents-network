package closedprofile

func signingTranscript(body []byte) []byte {
	if len(body) >= len(delegatedProfileMagic) && string(body[:len(delegatedProfileMagic)]) == delegatedProfileMagic {
		return append([]byte("ardents-closed-profile-v4\x00"), body...)
	}
	return append([]byte("ardents-closed-profile-v3\x00"), body...)
}
