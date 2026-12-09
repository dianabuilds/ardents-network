// Package ed25519key encodes and admits canonical Ed25519 private keys in
// unencrypted PKCS#8 PEM. It performs no I/O, key generation, signing or purpose
// selection. Input slices remain caller-owned and unchanged; callers must erase
// returned keys and PEM after their borrowers have joined. The codec clears its
// own explicit temporary secret buffers before returning. This does not promise
// erasure of every copy made by the runtime or standard-library internals.
package ed25519key
