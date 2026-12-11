package anchor

import _ "embed"

// Script is the browser-side JavaScript quote-anchoring runtime matching
// package anchor and htmldoc.SourceMap.
//
//go:embed quote_anchor.js
var Script string

// ScriptBytes is the raw UTF-8 bytes of Script.
//
//go:embed quote_anchor.js
var ScriptBytes []byte
