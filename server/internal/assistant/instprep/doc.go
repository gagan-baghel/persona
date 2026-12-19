// Package instprep prepares Assistant workspace instruction variants and opt-in
// indexed extension guide references for assistant.prepare.
//
//persona:layer library
package instprep

// ExtensionInstructionInlineLimitBytes is the UTF-8 byte threshold below or at which an
// extension's aggregated instruction block stays inline even in "indexed" mode.
const ExtensionInstructionInlineLimitBytes = 512
