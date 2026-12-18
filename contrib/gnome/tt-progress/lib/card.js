// What a task's detail page shows, from `tt show <id> --json`. Pure: no GI
// or Shell imports, so plain gjs can test it.

import {agentOf, ago} from './model.js';

export const MAX_ACTIVITY = 8;

const LABELS = {doing: 'in progress', todo: 'to do'};

/** "doing" → "in progress"; other statuses read as they are. */
export function statusLabel(status) {
    return LABELS[status] ?? status ?? '';
}

const ORDER = {doing: 0, todo: 1, done: 2};

/** An epic's tasks: in progress first, then to do, then done, then the rest. */
export function orderChildren(children) {
    return [...(children ?? [])].sort((a, b) => (ORDER[a.status] ?? 3) - (ORDER[b.status] ?? 3));
}

/** Markdown as plain reading text: no heading marks, emphasis or links; bullets as •. */
export function plainText(md) {
    return (md ?? '').split('\n').map(line => line
        .replace(/^#{1,6}\s+/, '')
        .replace(/^(\s*)[-*+]\s+/, '$1•  ')
        .replace(/\*\*(.+?)\*\*/g, '$1')
        .replace(/__(.+?)__/g, '$1')
        .replace(/`([^`]*)`/g, '$1')
        .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1'))
        .join('\n').trim();
}

/** "repo@0123456789ab" → "repo@0123456". */
export function shortCommit(c) {
    const i = c.lastIndexOf('@');
    return i >= 0 ? c.slice(0, i + 8) : c;
}

const join = parts => parts.filter(Boolean).join('  ·  ');

/** The detail page's content for one `tt show --json` item. */
export function card(item, nowMs) {
    const agent = agentOf(item.claimed_by);
    const since = ago(item.claimed_at, nowMs);
    const facts = [];
    const fact = (name, value) => value && facts.push([name, value]);
    fact('Priority', item.priority && item.priority !== 'normal' ? item.priority : '');
    fact('Tags', (item.tags ?? []).join(', '));
    fact('Repos', (item.repos ?? []).join(', '));
    fact('Jira', item.jira_key);
    fact('Spec', item.spec);
    fact('Dates', join([
        item.created && `created ${item.created}`,
        item.started && `started ${item.started}`,
        item.finished && `finished ${item.finished}`,
    ]));
    const log = [...(item.log ?? [])].reverse();
    return {
        status: statusLabel(item.status),
        who: agent ? [agent, since && `claimed ${since}`].filter(Boolean).join(' · ') : '',
        facts,
        description: plainText(item.description),
        sections: (item.sections ?? [])
            .map(s => ({name: s.name, text: plainText(s.text)}))
            .filter(s => s.text),
        activity: log.slice(0, MAX_ACTIVITY),
        olderActivity: Math.max(0, log.length - MAX_ACTIVITY),
        files: item.files ?? [],
        commits: (item.commits ?? []).map(shortCommit),
        isEpic: item.type === 'epic',
        progress: item.progress ?? null,
        children: orderChildren(item.children),
    };
}
