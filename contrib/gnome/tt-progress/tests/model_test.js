import {test, assert} from './harness.js';
import {agentOf, ago, events, menuModel, panelText, fraction, MAX_FEATURES, MAX_RECENT} from '../lib/model.js';

const NOW = Date.parse('2026-12-18T12:00:00+07:00');

function item(id, extra = {}) {
    return {id, project: id.split('-')[0], type: 'task', status: 'doing', title: `title ${id}`,
        epic: '', epic_title: '', claimed_by: '', claimed_at: '', started: '', finished: '', tags: [], path: `/x/${id}.md`, ...extra};
}

function snap({doing = [], epics = [], recent = []} = {}) {
    return {projects: ['wms'], counts: {todo: 0, doing: doing.length}, doing, epics, recent};
}

test('agentOf strips the claim suffix', () => {
    assert.equal(agentOf('claude-code-a1b2c3'), 'claude-code');
    assert.equal(agentOf('you-0f0f0f'), 'you');
    assert.equal(agentOf(''), '');
    assert.equal(agentOf('weird'), 'weird');
});

test('ago reads RFC 3339 with an offset', () => {
    assert.equal(ago('2026-12-18T11:59:30+07:00', NOW), 'just now');
    assert.equal(ago('2026-12-18T11:48:00+07:00', NOW), '12m ago');
    assert.equal(ago('2026-12-18T09:00:00+07:00', NOW), '3h ago');
    assert.equal(ago('2026-12-16T12:00:00+07:00', NOW), '2d ago');
    assert.equal(ago('', NOW), '');
    assert.equal(ago('garbage', NOW), '');
});

test('fraction is done over total, 0 when empty', () => {
    assert.equal(fraction({done: 1, total: 4}), 0.25);
    assert.equal(fraction({done: 0, total: 0}), 0);
});

test('panelText counts doing tasks, empty when idle or unknown', () => {
    assert.equal(panelText(null), '');
    assert.equal(panelText(snap()), '');
    assert.equal(panelText(snap({doing: [item('wms-1'), item('wms-2')]})), '2');
});

test('events: nothing on the first snapshot', () => {
    assert.deepEqual(events(null, snap({recent: [item('wms-1', {status: 'done'})]})), []);
});

test('events: a newly finished item names the agent that held it', () => {
    const prev = snap({doing: [item('wms-3', {claimed_by: 'claude-code-abc123'})]});
    const next = snap({recent: [item('wms-3', {status: 'done'})]});
    assert.deepEqual(events(prev, next), [
        {kind: 'finished', id: 'wms-3', title: 'title wms-3', agent: 'claude-code', path: '/x/wms-3.md', type: 'task'},
    ]);
});

test('events: items already in recent are not announced again', () => {
    const old = item('wms-1', {status: 'done'});
    assert.deepEqual(events(snap({recent: [old]}), snap({recent: [item('wms-2', {status: 'done'}), old]})).map(e => e.id), ['wms-2']);
});

test('events: a claim moving to another agent is a takeover', () => {
    const prev = snap({doing: [item('wms-3', {claimed_by: 'agy-111111'})]});
    const next = snap({doing: [item('wms-3', {claimed_by: 'claude-code-222222'})]});
    assert.deepEqual(events(prev, next), [
        {kind: 'takeover', id: 'wms-3', title: 'title wms-3', from: 'agy', agent: 'claude-code', path: '/x/wms-3.md', type: 'task'},
    ]);
});

test('events: a first claim or a re-claim by the same agent is quiet', () => {
    const prev = snap({doing: [item('wms-3', {claimed_by: 'agy-111111'})]});
    const next = snap({doing: [item('wms-3', {claimed_by: 'agy-333333'}), item('wms-4', {claimed_by: 'agy-444444'})]});
    assert.deepEqual(events(prev, next), []);
});

test('menuModel: working now, newest claim first', () => {
    const m = menuModel(snap({doing: [
        item('wms-1', {claimed_at: '2026-12-18T09:00:00+07:00'}),
        item('wms-2', {claimed_at: '2026-12-18T11:00:00+07:00'}),
    ]}));
    assert.deepEqual(m.working.map(i => i.id), ['wms-2', 'wms-1']);
});

test('menuModel: features with work in flight first, then by progress', () => {
    const e = (id, done, total, active, status = 'doing') => ({id, project: 'wms', status, title: id, done, total, active, tags: [], path: ''});
    const m = menuModel(snap({epics: [e('wms-1', 0, 0, 0, 'todo'), e('wms-2', 1, 4, 0), e('wms-3', 3, 4, 0), e('wms-4', 0, 2, 1)]}));
    assert.deepEqual(m.features.map(f => f.id), ['wms-4', 'wms-3', 'wms-2', 'wms-1']);
    assert.equal(m.moreFeatures, 0);
});

test('menuModel: caps features and recent', () => {
    const epics = Array.from({length: MAX_FEATURES + 3}, (_, i) => ({id: `wms-${i}`, status: 'doing', title: '', done: 0, total: 0, active: 0}));
    const recent = Array.from({length: 10}, (_, i) => item(`wms-${i}`, {status: 'done'}));
    const m = menuModel(snap({epics, recent}));
    assert.equal(m.features.length, MAX_FEATURES);
    assert.equal(m.moreFeatures, 3);
    assert.equal(m.recent.length, MAX_RECENT);
});

test('menuModel: empty when there is no snapshot', () => {
    assert.deepEqual(menuModel(null), {working: [], features: [], moreFeatures: 0, recent: [], todo: 0});
});
