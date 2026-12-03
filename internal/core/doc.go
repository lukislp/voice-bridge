// Package core is the domain of the bridge: sealed tokens, key rings and kids, PKCE, the
// server address rules, the link.v1 contract messages, the instance profile and locale
// resolution (ADR 0001, section 2).
//
// The core does no I/O. It reads no clock (the time is an argument), draws no randomness of
// its own (an io.Reader is an argument), opens no connection and writes no log. It imports
// the standard library only and knows no app: everything app-specific comes in through the
// profile. The architecture tests in internal/architecture hold it to that.
package core
