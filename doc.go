// Package terset encodes JSON data as Terset, a compact text format that
// language models read and write with fewer tokens than JSON.
//
// Encode and Decode convert ordered JSON values without loss. Marshal,
// Unmarshal, EncodeJSON and DecodeJSON do the same for Go values and JSON bytes.
// RulesFor returns the short rules a model needs to read one encoded text.
//
// WritePrompt asks a model to answer in rows. ReadRows and RowScanner read that
// answer. CreateLog, AppendLog and ReadLog keep an append-only log of records.
//
// A Go string holds text as UTF-8. A lone UTF-16 surrogate from a JSON escape is
// kept as its three WTF-8 bytes, so every JSON string survives a round trip.
//
// The package has no dependencies outside the standard library.
package terset
