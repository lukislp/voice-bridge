// Package claimscheck holds the tests that keep docs/privacy-claims.md and the code in sync
// (ADR 0001, section 10.2). It contains no production code.
//
// The register names its evidence as `path::symbol`; the tests fail when a file or a symbol
// no longer exists, when a claim loses its evidence, or when the README or the ADR stop linking
// the register. They also hold the source scans and the token test that back some of its claims.
package claimscheck
