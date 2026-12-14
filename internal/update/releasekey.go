package update

import "crypto/ed25519"

// ReleaseKey is the public half of the key that signs every release's
// SHA256SUMS. It was generated with `go run ./tools/release-sign keygen`; the
// private half is the MACHARBOR_SIGNING_KEY secret of the public repository,
// used only by the release workflow. Changing this key means every installed
// copy needs one manual update before it trusts releases again.
//
// It is a byte literal, not a string, so secret scanners do not mistake it
// for a credential.
var ReleaseKey = ed25519.PublicKey{
	0x95, 0xfe, 0x7e, 0x5f, 0x79, 0x3d, 0x87, 0xcb,
	0x6a, 0x9a, 0x5f, 0x59, 0xa9, 0x82, 0xd9, 0x45,
	0xea, 0xd6, 0xf3, 0xa2, 0x96, 0xc9, 0x47, 0x46,
	0xbb, 0xa9, 0xef, 0xd9, 0x62, 0x7c, 0xa2, 0x0f,
}
