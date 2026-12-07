// Package recordio owns bounded physical reads and initial request coalescing
// for Service Connection. It also reads one replacement record without
// prefetching the bytes that belong to the next setup stage or Stream. It uses
// the wire grammar and reports bytes and transport failures to the
// authenticator or original Stream actor. Callers retain the transport,
// authority checks, deadlines and join obligations.
package recordio
