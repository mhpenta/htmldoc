// Quote anchor format v1. Keeps DOM walking, visibility filtering, and text
// projection in sync with github.com/mhpenta/htmldoc and htmldoc/anchor.
(function(global) {
    'use strict';
    const VERSION = 1;
    const DEFAULT_HIGHLIGHT_ATTR = 'data-htmldoc-quote-highlight';
    const blocks = new Set('address article aside blockquote caption dd div dl dt figcaption figure footer h1 h2 h3 h4 h5 h6 header hr li main nav ol p pre section table tbody td tfoot th thead tr ul'.split(' '));
    const defaultExcludedTags = new Set('script style noscript template head button input select textarea ix:hidden ix:header'.split(' '));
    const isSpace = character => /\s/u.test(character);
    const normalizedCharacter = character => {
        if (character === '‘' || character === '’') return "'";
        if (character === '“' || character === '”') return '"';
        return isSpace(character) ? ' ' : character;
    };
    const structural = node => Boolean(node && node.nodeType === 1 && (blocks.has(node.localName) || node.localName === 'br'));

    function toSet(list) {
        return new Set(Array.isArray(list) ? list : []);
    }

    function compileVisibility(options = {}) {
        return {
            includeHidden: options.includeHidden === true,
            excludeTags: toSet(options.excludeTags),
            excludeClasses: toSet(options.excludeClasses),
            excludeIDs: toSet(options.excludeIDs),
            excludeAttributes: toSet(options.excludeAttributes),
        };
    }

    function hiddenStyle(styleText) {
        return (styleText || '').toLowerCase().split(';').some(declaration => {
            const colon = declaration.indexOf(':');
            if (colon < 0) return false;
            const key = declaration.slice(0, colon).trim();
            const rawVal = declaration.slice(colon + 1);
            const bang = rawVal.indexOf('!');
            if (bang >= 0 && rawVal.slice(bang + 1).trim() !== 'important') return false;
            const value = (bang >= 0 ? rawVal.slice(0, bang) : rawVal).trim();
            return key === 'display' && value === 'none' || key === 'visibility' && value === 'hidden';
        });
    }

    function excluded(node, vis) {
        if (defaultExcludedTags.has(node.localName) || vis.excludeTags.has(node.localName)) return true;
        if (node.id && vis.excludeIDs.has(node.id)) return true;
        if (vis.excludeClasses.size && [...node.classList].some(name => vis.excludeClasses.has(name))) return true;
        for (const attr of vis.excludeAttributes) {
            if (node.hasAttribute(attr)) return true;
        }
        if (!vis.includeHidden) {
            if (node.hasAttribute('hidden') || node.getAttribute('aria-hidden') === 'true') return true;
            if (hiddenStyle(node.getAttribute('style'))) return true;
        }
        return false;
    }

    function omitWhitespace(node, vis) {
        if (node.textContent.trim() !== '') return false;
        let prev = node.previousSibling;
        while (prev && (prev.nodeType === 8 || (prev.nodeType === 1 && excluded(prev, vis)))) {
            prev = prev.previousSibling;
        }
        let next = node.nextSibling;
        while (next && (next.nodeType === 8 || (next.nodeType === 1 && excluded(next, vis)))) {
            next = next.nextSibling;
        }
        return structural(prev) || structural(next);
    }

    // Mirrors internal/tree/footnote.go. A raised number can be nested
    // inside an inline link, span or font.
    function numericSuperscript(node) {
        if (!/^[0-9]{1,3}$/.test(node.textContent.trim())) return false;
        for (let p = node.parentElement; p && !structural(p); p = p.parentElement) {
            if (p.localName === 'sup') return true;
            let relative = false, raised = false, superscript = false;
            for (const declaration of (p.getAttribute('style') || '').split(';')) {
                const colon = declaration.indexOf(':');
                if (colon < 0) continue;
                const key = declaration.slice(0, colon).trim().toLowerCase();
                const value = declaration.slice(colon + 1).replace(/!\s*important\s*$/i, '').trim().toLowerCase();
                if (key === 'vertical-align') superscript = value === 'super';
                if (key === 'position') relative = value === 'relative';
                if (key === 'top') raised = value.startsWith('-') && /[1-9]/.test(value);
            }
            if (superscript || relative && raised) return true;
        }
        return false;
    }

    function buildDocument(document, options = {}) {
        const vis = compileVisibility(options);
        const root = options.rootSelector ? document.querySelector(options.rootSelector) : document.body;
        if (!root) throw new Error('source_unavailable');
        const parts = [];
        let text = '';
        let previousMarker = false;
        function boundary() {
            previousMarker = false;
            if (text.length && !isSpace(text[text.length - 1])) {
                parts.push({ text: '\n', boundary: true, start: text.length });
                text += '\n';
            }
        }
        function walk(node) {
            if (node.nodeType === 3) {
                if (!node.textContent || omitWhitespace(node, vis)) return;
                const marker = numericSuperscript(node);
                if ((previousMarker || marker) && /[\p{L}\p{N}]$/u.test(text.slice(-2)) &&
                    /^[\p{L}\p{N}]/u.test(node.textContent)) {
                    parts.push({ text: ' ', boundary: true, start: text.length });
                    text += ' ';
                }
                previousMarker = marker;
                parts.push({ text: node.textContent, node, start: text.length });
                text += node.textContent;
                return;
            }
            if (node.nodeType !== 1 || excluded(node, vis)) return;
            const block = blocks.has(node.localName) || node.localName === 'br';
            if (block) boundary();
            for (const child of node.childNodes) walk(child);
            if (block) boundary();
        }
        walk(root);
        return { text, parts, projection: null };
    }

    function project(parts) {
        let text = '';
        const starts = [], ends = [];
        let lastSpace = false;
        for (const part of parts) {
            let index = 0;
            for (const character of part.text) {
                const start = part.start + index, end = start + character.length;
                const normalized = normalizedCharacter(character);
                if (normalized === ' ' && lastSpace) {
                    ends[ends.length - 1] = end;
                } else {
                    text += normalized;
                    for (let unit = 0; unit < normalized.length; unit++) {
                        starts.push(start);
                        ends.push(end);
                    }
                    lastSpace = normalized === ' ';
                }
                index += character.length;
            }
        }
        let output = '';
        const outputStarts = [], outputEnds = [];
        for (let i = 0; i < text.length; i++) {
            if (text[i] === ' ' && /[.!?;:]/u.test(text[i - 1] || '') && /^[\p{L}"'‘’“”]/u.test(text.slice(i + 1))) continue;
            output += text[i]; outputStarts.push(starts[i]); outputEnds.push(ends[i]);
        }
        return { text: output, starts: outputStarts, ends: outputEnds };
    }

    function normalize(text) {
        return project([{ text, start: 0 }]).text;
    }

    function resolve(document, quote, prefix = '', suffix = '') {
        if (![quote, prefix, suffix].every(value => typeof value === 'string') ||
            !quote.trim() || quote.length > 32768 || prefix.length > 8192 || suffix.length > 8192) {
            return { status: 'invalid_quote_anchor' };
        }
        const query = normalize(quote).trim();
        const before = normalize(prefix).trim(), after = normalize(suffix).trim();
        const projection = document.projection || (document.projection = project(document.parts));
        const result = match(projection, query, before, after);
        // Quotes saved before numeric superscripts were separated may include
        // the joined word in the quote itself, its prefix or its suffix.
        if (result.status !== 'quote_not_found' && result.status !== 'quote_context_mismatch') return result;
        const keep = part => !(part.boundary && part.text === ' ');
        if (document.parts.every(keep)) return result;
        const legacy = match(project(document.parts.filter(keep)), query, before, after);
        return legacy.status === 'quote_not_found' ? result : legacy;
    }

    function match(projection, query, before, after) {
        const candidates = new Map();
        let found = false;
        for (let from = 0; from <= projection.text.length - query.length;) {
            const start = projection.text.indexOf(query, from);
            if (start < 0) break;
            const end = start + query.length;
            found = true;
            if ((!before || projection.text.slice(0, start).trimEnd().endsWith(before)) &&
                (!after || projection.text.slice(end).trimStart().startsWith(after))) {
                const range = { start: projection.starts[start], end: projection.ends[end - 1] };
                candidates.set(`${range.start}:${range.end}`, range);
            }
            from = start + 1;
        }
        if (candidates.size > 1) return { status: 'quote_ambiguous' };
        if (!candidates.size) return { status: found ? 'quote_context_mismatch' : 'quote_not_found' };
        return { status: 'resolved', ...candidates.values().next().value };
    }

    function clear(document, options = {}) {
        const attr = options.highlightAttr || DEFAULT_HIGHLIGHT_ATTR;
        document.querySelectorAll(`[${attr}]`).forEach(element => {
            element.replaceWith(...element.childNodes);
        });
        if (document.body) document.body.normalize();
    }

    function apply(document, anchor, options = {}) {
        if (!anchor || anchor.version !== VERSION) return { status: 'unsupported_anchor_version' };
        clear(document, options);
        const source = buildDocument(document, options);
        let result = resolve(source, anchor.quote, anchor.prefix, anchor.suffix);
        if (options.allowContextRecovery === true && result.status === 'quote_context_mismatch') {
            result = resolve(source, anchor.quote);
        }
        if (result.status !== 'resolved') return result;
        const attr = options.highlightAttr || DEFAULT_HIGHLIGHT_ATTR;
        const bg = options.highlightBackground || 'rgb(255, 245, 157)';
        let first = null;
        for (const part of source.parts) {
            if (!part.node || part.start >= result.end || part.start + part.text.length <= result.start) continue;
            const start = Math.max(0, result.start - part.start);
            const end = Math.min(part.text.length, result.end - part.start);
            if (start >= end) continue;
            const range = document.createRange();
            range.setStart(part.node, start);
            range.setEnd(part.node, end);
            const span = document.createElement('span');
            span.setAttribute(attr, 'true');
            if (bg) span.style.backgroundColor = bg;
            range.surroundContents(span);
            if (!first) first = span;
        }
        if (!first) return { status: 'quote_not_found' };
        if (options.scroll !== false && typeof first.scrollIntoView === 'function') {
            first.scrollIntoView({ behavior: 'instant', block: 'center', inline: 'nearest' });
        }
        return result;
    }

    const api = { version: VERSION, buildDocument, normalize, resolve, clear, apply };
    if (global) global.HTMLDocQuoteAnchor = api;
    if (typeof module !== 'undefined' && module.exports) module.exports = api;
})(typeof window !== 'undefined' ? window : globalThis);
