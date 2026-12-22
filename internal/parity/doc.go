// Package parity has only tests. They run the same scenario on a standalone
// process and on a distributed setup (Main, two ingestors and an analyzer),
// with the real binary, and compare what a user sees. They also fail when a
// feature of the standalone role goes away (docs/parity-tests.md).
package parity
