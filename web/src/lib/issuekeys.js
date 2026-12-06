// Ticket keys in text. A workspace prefix can be used for local links,
// or rendered prose can resolve candidates against the issue catalog.

// The rule runs once over each piece of text and never scans a run of
// characters twice, so a long token or a line of underscores stays fast.

// usablePrefix returns the prefix when it can name keys (letters and digits
// only), or '' when it cannot.
export function usablePrefix(prefix) {
	return typeof prefix === 'string' && /^[A-Za-z0-9]+$/.test(prefix) ? prefix : '';
}

// keyPattern matches either a URL (left as text) or a key. A key:
// - starts at a word boundary outside a URL or a longer path;
// - is not glued to letters, digits or hyphens after it, nor followed by a
//   file extension (DW-12a, DW-12-2, DW-12.md).
// A URL starts only where a scheme or www. starts a word, so a long run of
// letters is read once.
function keyPattern(key) {
	return new RegExp(
		`((?<![\\w+.-])(?:[A-Za-z][\\w+.-]*:\\/\\/|www\\.)\\S*)` +
			`|(?<![\\w/\\\\-])${key}(?![\\w-]|\\.\\w)`,
		'g'
	);
}

// splitIssueKeys recognizes canonical keys for the active prefix.
export function splitIssueKeys(text, prefix = '') {
	const p = usablePrefix(prefix);
	return splitKeys(text, p && `${p}-[1-9]\\d*`);
}

// splitIssueRefs collects prose candidates. The database checks which exist.
export function splitIssueRefs(text) {
	return splitKeys(text, '(?:[A-Za-z0-9][A-Za-z0-9-]*/)?[A-Za-z][A-Za-z0-9]*-\\d+');
}

function splitKeys(text, key) {
	const s = String(text ?? '');
	if (!key || !s) return s ? [{ kind: 'text', text: s }] : [];
	const out = [];
	let last = 0;
	for (const m of s.matchAll(keyPattern(key))) {
		if (m[1] !== undefined) continue; // a URL: stays in the text around it
		if (m.index > last) out.push({ kind: 'text', text: s.slice(last, m.index) });
		out.push({ kind: 'key', text: m[0] });
		last = m.index + m[0].length;
	}
	if (last < s.length) out.push({ kind: 'text', text: s.slice(last) });
	return out;
}

export const issueHref = (key) => '/issue/' + encodeURIComponent(key);

export function issueLinkLabel(link, workspaceId) {
	if (link.noAccess) return `${link.key} · no access`;
	return link.workspaceId === workspaceId ? link.key : `${link.key} · ${link.workspace}`;
}

export function issueLinkTitle(link, workspaceId) {
	const label = issueLinkLabel(link, workspaceId);
	return link.title ? `${label} — ${link.title}` : label;
}

export function groupIssueLinks(links, workspaceId) {
	const groups = new Map();
	for (const link of links) {
		const heading = link.noAccess ? 'no access' : link.workspaceId === workspaceId ? '' : link.workspace;
		if (!groups.has(heading)) groups.set(heading, []);
		groups.get(heading).push(link);
	}
	return groups;
}
