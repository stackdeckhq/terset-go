// Package terset encodes JSON data as Terset, a compact text format that
// language models read and write with fewer tokens than JSON.
//
// Encode and Decode convert ordered JSON values without loss. EncodeJSON,
// EncodeJSONWithRules and DecodeJSON work on JSON bytes, and Marshal,
// MarshalWithRules and Unmarshal work on Go values. EncodeJSON rejects raw JSON
// integer literals outside the IEEE 754 safe integer range, Marshal rejects
// Go integers that binary64 cannot hold exactly, and ParseJSON parses JSON
// numbers as binary64 directly.
// RulesFor returns the short rules a model needs to read one encoded text.
//
// WritePrompt asks a model to answer in rows. ReadRows and RowScanner read that
// answer. CreateLog, AppendLog and ReadLog keep an append-only log of records.
//
// JSON text can hold a lone UTF-16 surrogate as an escape, which UTF-8 cannot.
// ParseJSON, Encode, Decode, EncodeJSON and DecodeJSON keep it: a Value holds it
// as its three WTF-8 bytes. Marshal and Unmarshal work with Go strings, so they
// need valid UTF-8 and return an error for a lone surrogate.
//
// The package has no dependencies outside the standard library.
package terset
