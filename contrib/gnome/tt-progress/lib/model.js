// What the menu, the top bar and the toasts show, from `tt status --json`
// snapshots. Pure: no GI or Shell imports, so plain gjs can test it.

export const MAX_FEATURES = 8;
export const MAX_RECENT = 5;

/** "claude-code-a1b2c3" → "claude-code": the agent behind a claim id. */
export function agentOf(claim) {
    if (!claim)
        return '';
    const i = claim.lastIndexOf('-');
    return i > 0 ? claim.slice(0, i) : claim;
}

/** "12m ago" for an RFC 3339 time; '' when it can't be read. */
export function ago(iso, nowMs) {
    const t = Date.parse(iso ?? '');
    if (Number.isNaN(t))
        return '';
    const s = Math.max(0, Math.floor((nowMs - t) / 1000));
    if (s < 60)
        return 'just now';
    if (s < 3600)
        return `${Math.floor(s / 60)}m ago`;
    if (s < 86400)
        return `${Math.floor(s / 3600)}h ago`;
    return `${Math.floor(s / 86400)}d ago`;
}

/** An epic's share done, 0..1. */
export function fraction({done, total}) {
    return total > 0 ? done / total : 0;
}

/** Top-bar text: how many tasks are being worked on ('' when none). */
export function panelText(snap) {
    const n = snap?.doing?.length ?? 0;
    return n > 0 ? String(n) : '';
}

function brief(it) {
    return {id: it.id, title: it.title, path: it.path, type: it.type};
}

/**
 * Toasts between two snapshots: items that newly finished, and claims that
 * moved to a different agent. The first snapshot announces nothing.
 */
export function events(prev, next) {
    if (!prev || !next)
        return [];
    const out = [];
    const wasDoing = new Map((prev.doing ?? []).map(i => [i.id, i]));
    const seen = new Set((prev.recent ?? []).map(i => i.id));
    for (const it of next.recent ?? []) {
        if (seen.has(it.id))
            continue;
        out.push({kind: 'finished', ...brief(it), agent: agentOf(wasDoing.get(it.id)?.claimed_by ?? it.claimed_by)});
    }
    for (const it of next.doing ?? []) {
        const before = wasDoing.get(it.id);
        const from = agentOf(before?.claimed_by);
        const to = agentOf(it.claimed_by);
        if (from && to && from !== to)
            out.push({kind: 'takeover', ...brief(it), from, agent: to});
    }
    return out;
}

/** The menu's three sections, sorted and capped. */
export function menuModel(snap) {
    if (!snap)
        return {working: [], features: [], moreFeatures: 0, recent: [], todo: 0};
    const working = [...(snap.doing ?? [])].sort((a, b) =>
        (Date.parse(b.claimed_at) || 0) - (Date.parse(a.claimed_at) || 0));
    const rank = e => (e.active > 0 ? 0 : e.done > 0 || e.status === 'doing' ? 1 : 2);
    const features = [...(snap.epics ?? [])].sort((a, b) =>
        rank(a) - rank(b) || fraction(b) - fraction(a) || b.done - a.done);
    return {
        working,
        features: features.slice(0, MAX_FEATURES),
        moreFeatures: Math.max(0, features.length - MAX_FEATURES),
        recent: (snap.recent ?? []).slice(0, MAX_RECENT),
        todo: snap.counts?.todo ?? 0,
    };
}
