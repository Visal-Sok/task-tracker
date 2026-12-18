import {test, assert} from './harness.js';
import {card, orderChildren, plainText, shortCommit, statusLabel, MAX_ACTIVITY} from '../lib/card.js';

const NOW = Date.parse('2026-12-18T12:00:00+07:00');

function shown(extra = {}) {
    return {id: 'wms-6', project: 'wms', type: 'task', status: 'doing', title: 'Revenue tiles API',
        priority: 'normal', parent: 'wms-2', epic: 'wms-2', epic_title: 'Revenue tiles',
        claimed_by: 'agy-a1b2c3', claimed_at: '2026-12-18T10:00:00+07:00', created: '2026-12-17',
        started: '2026-12-18', finished: '', jira_key: '', spec: '', tags: ['feature', 'ui'],
        repos: ['wms-frontend', 'gateway'], files: [], commits: [], description: '', sections: [],
        log: [], children: [], path: '/x/wms-6.md', ...extra};
}

test('statusLabel speaks plainly', () => {
    assert.equal(statusLabel('doing'), 'in progress');
    assert.equal(statusLabel('todo'), 'to do');
    assert.equal(statusLabel('done'), 'done');
    assert.equal(statusLabel('parked'), 'parked');
});

test('orderChildren puts work in progress first, finished last', () => {
    const kids = [
        {id: 'wms-3', status: 'done'}, {id: 'wms-4', status: 'todo'},
        {id: 'wms-5', status: 'doing'}, {id: 'wms-6', status: 'dropped'}, {id: 'wms-7', status: 'todo'},
    ];
    assert.deepEqual(orderChildren(kids).map(k => k.id), ['wms-5', 'wms-4', 'wms-7', 'wms-3', 'wms-6']);
});

test('plainText drops markdown marks but keeps the words', () => {
    assert.equal(plainText('### Follow-ups\n- **one** `two`\n* three\n[link](http://x)'),
        'Follow-ups\n•  one two\n•  three\nlink');
    assert.equal(plainText(''), '');
});

test('shortCommit trims the sha to 7', () => {
    assert.equal(shortCommit('wms-frontend@0123456789abcdef'), 'wms-frontend@0123456');
    assert.equal(shortCommit('abc'), 'abc');
});

test('card says who has it and for how long', () => {
    const c = card(shown(), NOW);
    assert.equal(c.status, 'in progress');
    assert.equal(c.who, 'agy · claimed 2h ago');
    assert.equal(card(shown({claimed_by: '', claimed_at: '', status: 'todo'}), NOW).who, '');
});

test('card facts skip what is empty or default', () => {
    const facts = card(shown(), NOW).facts;
    assert.deepEqual(facts, [
        ['Tags', 'feature, ui'],
        ['Repos', 'wms-frontend, gateway'],
        ['Dates', 'created 2026-12-17  ·  started 2026-12-18'],
    ]);
    const more = card(shown({priority: 'high', jira_key: 'ECS-12', spec: 'zone-spec.md', tags: [], repos: [], finished: '2026-12-19'}), NOW).facts;
    assert.deepEqual(more.map(f => f[0]), ['Priority', 'Jira', 'Spec', 'Dates']);
    assert.equal(more[3][1], 'created 2026-12-17  ·  started 2026-12-18  ·  finished 2026-12-19');
});

test('card activity is newest first and capped', () => {
    const log = Array.from({length: MAX_ACTIVITY + 3}, (_, i) => ({date: `2026-12-${10 + i}`, text: `step ${i}`, actor: 'you'}));
    const c = card(shown({log}), NOW);
    assert.equal(c.activity.length, MAX_ACTIVITY);
    assert.equal(c.activity[0].text, `step ${MAX_ACTIVITY + 2}`);
    assert.equal(c.olderActivity, 3);
});

test('card sections and description come out as plain text', () => {
    const c = card(shown({description: 'Why: **fast**', sections: [{name: 'Plan', text: '- a'}, {name: 'Summary', text: ''}]}), NOW);
    assert.equal(c.description, 'Why: fast');
    assert.deepEqual(c.sections, [{name: 'Plan', text: '•  a'}]);
});

test('card for an epic carries progress and ordered tasks', () => {
    const c = card(shown({type: 'epic', progress: {done: 1, total: 2},
        children: [{id: 'wms-7', status: 'done'}, {id: 'wms-8', status: 'doing'}]}), NOW);
    assert.equal(c.isEpic, true);
    assert.deepEqual(c.progress, {done: 1, total: 2});
    assert.deepEqual(c.children.map(k => k.id), ['wms-8', 'wms-7']);
});
