// Top-bar item and its menu.
//
// Top bar: a check-box icon, plus the number of tasks being worked on when
// there are any. Menu (560 px, roomy two-line rows, titles wrap):
//   list page: WORKING NOW (claimed tasks: agent, how long, which feature),
//     FEATURES (open epics with a progress bar; click one to unfold its
//     tasks), RECENTLY FINISHED (last 5).
//   detail page: click any task (or "Feature details") for a readable card:
//     status, who has it, facts, description, plan/summary, activity, files,
//     commits; an epic's card lists its tasks. Back returns; "Open file" is
//     there for the raw markdown.
// Rows keep the menu open; the body scrolls when it outgrows the screen.
// Read-only.

import Clutter from 'gi://Clutter';
import GLib from 'gi://GLib';
import GObject from 'gi://GObject';
import Pango from 'gi://Pango';
import St from 'gi://St';

import * as Main from 'resource:///org/gnome/shell/ui/main.js';
import * as PanelMenu from 'resource:///org/gnome/shell/ui/panelMenu.js';
import * as PopupMenu from 'resource:///org/gnome/shell/ui/popupMenu.js';

import {card, orderChildren, statusLabel} from './lib/card.js';
import {agentOf, ago, fraction, menuModel, panelText} from './lib/model.js';

const MAX_FILES = 10;

function hideOrnament(mi) {
    if (PopupMenu.Ornament?.HIDDEN !== undefined)
        mi.setOrnament(PopupMenu.Ornament.HIDDEN);
}

function label(text, styleClass, {wrap = false, ...props} = {}) {
    const l = new St.Label({text, style_class: styleClass, ...props});
    if (wrap) {
        l.clutter_text.line_wrap = true;
        l.clutter_text.line_wrap_mode = Pango.WrapMode.WORD_CHAR;
        l.clutter_text.ellipsize = Pango.EllipsizeMode.NONE;
    }
    return l;
}

function staticItem(styleClass) {
    const mi = new PopupMenu.PopupBaseMenuItem({reactive: false, can_focus: false, style_class: styleClass});
    hideOrnament(mi);
    return mi;
}

function sectionHeader(text, count) {
    const mi = staticItem('tt-section');
    const l = label(text, 'tt-section-label');
    l.clutter_text.ellipsize = Pango.EllipsizeMode.NONE;
    mi.add_child(l);
    if (count)
        mi.add_child(label(count, 'tt-section-count'));
    return mi;
}

function notice(text, indent = false) {
    const mi = staticItem(indent ? 'tt-notice tt-notice-indent' : 'tt-notice');
    mi.add_child(label(text, 'tt-muted', {wrap: true, x_expand: true}));
    return mi;
}

function textBlock(text, styleClass = 'tt-body') {
    const mi = staticItem('tt-block');
    mi.add_child(label(text, styleClass, {wrap: true, x_expand: true}));
    return mi;
}

function progressTrack(frac) {
    // default fixed layout: the fill sits at x = 0 and only its width changes
    const track = new St.Widget({style_class: 'tt-track', x_expand: true});
    const fill = new St.Widget({style_class: 'tt-fill'});
    track.add_child(fill);
    track.connect('notify::width', () => {
        fill.width = Math.round(track.width * frac);
    });
    return track;
}

function button(text, iconName, onClick) {
    const box = new St.BoxLayout({style_class: 'tt-btn-box'});
    if (iconName)
        box.add_child(new St.Icon({icon_name: iconName, style_class: 'tt-btn-icon'}));
    if (text)
        box.add_child(label(text, 'tt-btn-label', {y_align: Clutter.ActorAlign.CENTER}));
    const b = new St.Button({style_class: 'tt-btn', can_focus: true, y_align: Clutter.ActorAlign.CENTER, child: box});
    b.connect('clicked', () => onClick());
    return b;
}

const GLYPHS = {doing: 'tt-glyph-doing', done: 'tt-glyph-done', todo: 'tt-glyph-todo'};
const glyphClass = status => GLYPHS[status] ?? 'tt-glyph-other';

const join = parts => parts.filter(Boolean).join('  ·  ');

// A clickable row that runs its handler without closing the menu (the
// stock item emits 'activate', which closes it).
const TtRow = GObject.registerClass(
class TtRow extends PopupMenu.PopupBaseMenuItem {
    _init(onClick, styleClass = 'tt-row') {
        super._init({style_class: styleClass});
        hideOrnament(this);
        this._onClick = onClick;
    }

    activate(_event) {
        this._onClick();
    }
});

export const TtIndicator = GObject.registerClass(
class TtIndicator extends PanelMenu.Button {
    /**
     * @param {object} handlers
     * @param {function(string): void} handlers.onOpen - open an item's file
     * @param {function(): void} handlers.onRefresh - read tt again now
     * @param {function(string): Promise<object>} handlers.fetchItem - `tt show <id> --json`
     */
    _init({onOpen, onRefresh, fetchItem}) {
        super._init(0.5, 'tt progress', false);
        this._onOpen = onOpen;
        this._fetchItem = fetchItem;
        this._snapshot = null;
        this._error = '';
        this._stack = []; // ids of the detail pages, innermost last; empty = the list
        this._expanded = null; // the feature unfolded on the list
        this._items = new Map(); // id → {data, error, gen, loading}
        this._gen = 0; // bumps with each snapshot, so cards refetch when tt changes
        this._renderId = 0;

        const pill = new St.BoxLayout({style_class: 'tt-pill', y_align: Clutter.ActorAlign.CENTER});
        pill.add_child(new St.Icon({icon_name: 'checkbox-checked-symbolic', style_class: 'system-status-icon'}));
        this._count = new St.Label({style_class: 'tt-pill-count', y_align: Clutter.ActorAlign.CENTER, visible: false});
        pill.add_child(this._count);
        this.add_child(pill);

        this.menu.actor.add_style_class_name('tt-menu');
        this.menu.box.add_style_class_name('tt-menu-box');

        const head = staticItem('tt-head');
        head.add_child(label('Task tracker', 'tt-head-title', {y_align: Clutter.ActorAlign.CENTER}));
        this._summary = label('', 'tt-head-summary tt-muted', {x_expand: true, y_align: Clutter.ActorAlign.CENTER});
        head.add_child(this._summary);
        head.add_child(button('', 'view-refresh-symbolic', () => onRefresh()));
        this.menu.addMenuItem(head);

        this._nav = new PopupMenu.PopupMenuSection();
        this.menu.addMenuItem(this._nav);

        // the body scrolls: an unfolded feature or a long card can outgrow the screen
        this._section = new PopupMenu.PopupMenuSection();
        this.menu.addMenuItem(this._section);
        this.menu.box.remove_child(this._section.actor);
        this._scroll = new St.ScrollView({
            style_class: 'tt-scroll',
            hscrollbar_policy: St.PolicyType.NEVER,
            vscrollbar_policy: St.PolicyType.AUTOMATIC,
            overlay_scrollbars: true,
            child: this._section.actor,
        });
        this.menu.box.add_child(this._scroll);

        this.menu.connect('open-state-changed', (_m, open) => {
            if (open) {
                this._fitHeight();
                this._render();
            } else {
                this._stack = [];
            }
        });
        this._syncStyle();
        this._styleId = St.Settings.get().connect('notify::color-scheme', () => this._syncStyle());
        this.connect('destroy', () => {
            this._destroyed = true;
            St.Settings.get().disconnect(this._styleId);
            if (this._renderId)
                GLib.source_remove(this._renderId);
            this._renderId = 0;
        });
        this.update(null, '');
    }

    /**
     * @param {object|null} snapshot - `tt status --json` output
     * @param {string} error - why the last read failed ('' when it worked)
     */
    update(snapshot, error) {
        this._snapshot = snapshot;
        this._error = error;
        this._gen++;
        const text = panelText(snapshot);
        this._count.text = text;
        this._count.visible = text !== '';
        if (this.menu.isOpen)
            this._render();
    }

    /** Opens the menu on one item's card (a toast was clicked). */
    showItem(id) {
        this._stack = [id];
        if (this.menu.isOpen)
            this._render({top: true});
        else
            this.menu.open();
    }

    _syncStyle() {
        const variant = typeof Main.getStyleVariant === 'function' ? Main.getStyleVariant() : '';
        const dark = variant ? variant === 'dark' : St.Settings.get().color_scheme === St.SystemColorScheme.PREFER_DARK;
        this.menu.actor.remove_style_class_name(dark ? 'tt-light' : 'tt-dark');
        this.menu.actor.add_style_class_name(dark ? 'tt-dark' : 'tt-light');
    }

    // Keep the menu on screen: the body scrolls past ~80% of the work area.
    _fitHeight() {
        const wa = Main.layoutManager.getWorkAreaForMonitor(Main.layoutManager.primaryIndex);
        const scale = St.ThemeContext.get_for_stage(global.stage).scale_factor;
        const max = Math.max(240, Math.floor(wa.height * 0.8 / scale) - 120);
        this._scroll.style = `max-height: ${max}px;`;
    }

    // ── navigation ──

    // Rows are rebuilt from their own click handler: do it after the event.
    _later(fn) {
        if (this._renderId)
            GLib.source_remove(this._renderId);
        this._renderId = GLib.idle_add(GLib.PRIORITY_DEFAULT, () => {
            this._renderId = 0;
            if (!this._destroyed)
                fn();
            return GLib.SOURCE_REMOVE;
        });
    }

    _go(id) {
        this._later(() => {
            this._stack.push(id);
            this._render({top: true});
        });
    }

    _back() {
        this._later(() => {
            this._stack.pop();
            this._render({top: true});
        });
    }

    _toggle(epicId) {
        this._later(() => {
            this._expanded = this._expanded === epicId ? null : epicId;
            this._render();
        });
    }

    // The card for id: cached per snapshot; a stale one is shown while the
    // fresh one loads, so a live update doesn't flash "Loading…".
    _item(id) {
        const cur = this._items.get(id);
        if (cur && (cur.gen === this._gen || cur.loading))
            return cur;
        const entry = {...cur, gen: this._gen, loading: true};
        this._items.set(id, entry);
        this._fetchItem(id).then(data => {
            this._items.set(id, {data, error: '', gen: entry.gen, loading: false});
        }).catch(e => {
            this._items.set(id, {data: cur?.data, error: e.message, gen: entry.gen, loading: false});
        }).finally(() => {
            if (!this._destroyed && this.menu.isOpen && (this._stack.at(-1) === id || this._expanded === id))
                this._render();
        });
        return entry;
    }

    // ── pages ──

    _render({top = false} = {}) {
        // the menu still points at the hovered row: drop that before it goes,
        // or the Shell touches it after it is destroyed
        for (const sec of [this._nav, this._section]) {
            for (const mi of sec._getMenuItems()) {
                if (mi.active)
                    mi.active = false;
            }
            sec.removeAll();
        }
        const snap = this._snapshot;
        const m = menuModel(snap);
        this._summary.text = snap
            ? join([`${m.working.length} in progress`, `${m.todo} to do`, snap.projects.join(', ')])
            : '';
        if (this._error) {
            const mi = staticItem('tt-trouble');
            mi.add_child(label(`Can't read tt: ${this._error}`, 'tt-trouble-text', {wrap: true, x_expand: true}));
            this._nav.addMenuItem(mi);
        }
        const id = this._stack.at(-1);
        if (id)
            this._renderDetail(id);
        else
            this._renderList(m);
        this._section.addMenuItem(staticItem('tt-bottom'));
        if (top)
            this._section.actor.vadjustment?.set_value(0);
    }

    _renderList(m) {
        if (!this._snapshot) {
            if (!this._error)
                this._section.addMenuItem(notice('Loading…'));
            return;
        }
        const now = GLib.get_real_time() / 1000;

        this._section.addMenuItem(sectionHeader('WORKING NOW', m.working.length ? String(m.working.length) : ''));
        if (m.working.length === 0)
            this._section.addMenuItem(notice('Nobody is working on anything right now.'));
        for (const it of m.working)
            this._section.addMenuItem(this._workingRow(it, now));

        if (m.features.length) {
            this._section.addMenuItem(sectionHeader('FEATURES', String(m.features.length + m.moreFeatures)));
            for (const ep of m.features) {
                this._section.addMenuItem(this._featureRow(ep));
                if (this._expanded === ep.id)
                    this._addFeatureTasks(ep.id, now);
            }
            if (m.moreFeatures)
                this._section.addMenuItem(notice(`+ ${m.moreFeatures} more: tt epics`));
        }

        if (m.recent.length) {
            this._section.addMenuItem(sectionHeader('RECENTLY FINISHED', ''));
            for (const it of m.recent)
                this._section.addMenuItem(this._recentRow(it));
        }
    }

    _row(onClick, glyph, styleClass = 'tt-row') {
        const mi = new TtRow(onClick, styleClass);
        mi.add_child(new St.Widget({style_class: `tt-glyph ${glyph}`, y_align: Clutter.ActorAlign.START}));
        const box = new St.BoxLayout({vertical: true, x_expand: true, style_class: 'tt-row-text'});
        mi.add_child(box);
        return [mi, box];
    }

    _workingRow(it, now) {
        const [mi, box] = this._row(() => this._go(it.id), 'tt-glyph-doing');
        box.add_child(label(it.title, 'tt-title', {wrap: true}));
        const meta = new St.BoxLayout({style_class: 'tt-meta'});
        meta.add_child(label(it.id, 'tt-id'));
        meta.add_child(label(agentOf(it.claimed_by) || 'unclaimed', 'tt-agent'));
        meta.add_child(label(join([ago(it.claimed_at, now), it.epic_title]), 'tt-muted', {x_expand: true}));
        box.add_child(meta);
        return mi;
    }

    _featureRow(ep) {
        const open = this._expanded === ep.id;
        const [mi, box] = this._row(() => this._toggle(ep.id), ep.active > 0 ? 'tt-glyph-doing' : 'tt-glyph-epic',
            open ? 'tt-row tt-row-open' : 'tt-row');
        const top = new St.BoxLayout({});
        top.add_child(label(ep.title, 'tt-title', {wrap: true, x_expand: true}));
        top.add_child(label(`${ep.done}/${ep.total}`, 'tt-ratio'));
        top.add_child(new St.Icon({
            icon_name: open ? 'pan-down-symbolic' : 'pan-end-symbolic',
            style_class: 'tt-chevron', y_align: Clutter.ActorAlign.CENTER,
        }));
        box.add_child(top);
        box.add_child(progressTrack(fraction(ep)));
        const left = ep.total - ep.done;
        box.add_child(label(join([
            ep.id,
            ep.active ? `${ep.active} in progress` : '',
            ep.total === 0 ? 'no tasks yet' : left > 0 ? `${left} left` : 'all tasks done',
        ]), 'tt-muted'));
        return mi;
    }

    // An unfolded feature: its tasks, then a way into the feature's own card.
    _addFeatureTasks(epicId, now) {
        const it = this._item(epicId);
        if (!it.data) {
            this._section.addMenuItem(notice(it.error ? `Can't load tasks: ${it.error}` : 'Loading tasks…', true));
            return;
        }
        const kids = orderChildren(it.data.children);
        if (kids.length === 0)
            this._section.addMenuItem(notice('No tasks yet.', true));
        for (const k of kids)
            this._section.addMenuItem(this._childRow(k, now));
        const [mi, box] = this._row(() => this._go(epicId), 'tt-glyph-none', 'tt-row tt-child');
        box.add_child(label('Feature details', 'tt-link'));
        this._section.addMenuItem(mi);
    }

    _childRow(k, now) {
        const [mi, box] = this._row(() => this._go(k.id), glyphClass(k.status), 'tt-row tt-child');
        box.add_child(label(k.title, k.status === 'done' ? 'tt-title tt-title-done' : 'tt-title', {wrap: true}));
        const meta = new St.BoxLayout({style_class: 'tt-meta'});
        meta.add_child(label(k.id, 'tt-id'));
        if (k.status === 'doing')
            meta.add_child(label(agentOf(k.claimed_by) || 'unclaimed', 'tt-agent'));
        meta.add_child(label(join([
            statusLabel(k.status),
            k.status === 'doing' ? ago(k.claimed_at, now) : '',
            k.status === 'done' ? k.finished : '',
        ]), 'tt-muted', {x_expand: true}));
        box.add_child(meta);
        return mi;
    }

    _recentRow(it) {
        const [mi, box] = this._row(() => this._go(it.id), 'tt-glyph-done');
        box.add_child(label(it.title, 'tt-title tt-title-done', {wrap: true}));
        box.add_child(label(join([it.id, it.type === 'epic' ? 'feature' : it.epic_title, it.finished]), 'tt-muted'));
        return mi;
    }

    _renderDetail(id) {
        const it = this._item(id);
        const nav = staticItem('tt-nav');
        const back = button(this._stack.length > 1 ? `Back to ${this._stack.at(-2)}` : 'Back', 'go-previous-symbolic', () => this._back());
        nav.add_child(back);
        nav.add_child(new St.Widget({x_expand: true}));
        nav.add_child(label(id, 'tt-id', {y_align: Clutter.ActorAlign.CENTER}));
        if (it.data?.path) {
            nav.add_child(button('Open file', 'document-open-symbolic', () => {
                this.menu.close();
                this._onOpen(it.data.path);
            }));
        }
        this._nav.addMenuItem(nav);

        if (!it.data) {
            this._section.addMenuItem(notice(it.error ? `Can't load ${id}: ${it.error}` : 'Loading…'));
            return;
        }
        const d = it.data;
        const now = GLib.get_real_time() / 1000;
        const c = card(d, now);

        const head = staticItem('tt-detail-head');
        const col = new St.BoxLayout({vertical: true, x_expand: true, style_class: 'tt-detail-col'});
        col.add_child(label(d.title, 'tt-detail-title', {wrap: true}));
        const line = new St.BoxLayout({style_class: 'tt-meta'});
        line.add_child(label(c.status, `tt-status tt-status-${d.status}`, {y_align: Clutter.ActorAlign.CENTER}));
        if (c.isEpic)
            line.add_child(label('feature', 'tt-status tt-status-kind', {y_align: Clutter.ActorAlign.CENTER}));
        if (c.who)
            line.add_child(label(c.who, 'tt-agent', {y_align: Clutter.ActorAlign.CENTER}));
        col.add_child(line);
        if (d.epic && d.epic !== d.id) {
            const link = new St.Button({style_class: 'tt-linkbtn', can_focus: true, x_align: Clutter.ActorAlign.START,
                child: label(`Part of ${d.epic_title || d.epic}  ›`, 'tt-link', {wrap: true})});
            link.connect('clicked', () => this._go(d.epic));
            col.add_child(link);
        }
        head.add_child(col);
        this._section.addMenuItem(head);

        if (c.facts.length) {
            const facts = staticItem('tt-facts');
            const grid = new St.BoxLayout({vertical: true, x_expand: true, style_class: 'tt-facts-col'});
            for (const [k, v] of c.facts) {
                const row = new St.BoxLayout({style_class: 'tt-fact'});
                row.add_child(label(k, 'tt-fact-name tt-muted'));
                row.add_child(label(v, 'tt-fact-value', {wrap: true, x_expand: true}));
                grid.add_child(row);
            }
            facts.add_child(grid);
            this._section.addMenuItem(facts);
        }

        if (c.isEpic) {
            const p = c.progress ?? {done: 0, total: 0};
            this._section.addMenuItem(sectionHeader('TASKS', `${p.done} of ${p.total} done`));
            const bar = staticItem('tt-block');
            bar.add_child(progressTrack(p.total ? p.done / p.total : 0));
            this._section.addMenuItem(bar);
            if (c.children.length === 0)
                this._section.addMenuItem(notice('No tasks yet.'));
            for (const k of c.children)
                this._section.addMenuItem(this._childRow(k, now));
        }

        if (c.description) {
            this._section.addMenuItem(sectionHeader('DESCRIPTION', ''));
            this._section.addMenuItem(textBlock(c.description));
        }
        for (const s of c.sections) {
            this._section.addMenuItem(sectionHeader(s.name.toUpperCase(), ''));
            this._section.addMenuItem(textBlock(s.text));
        }
        if (!c.description && c.sections.length === 0 && !c.isEpic)
            this._section.addMenuItem(textBlock('No description yet.', 'tt-muted'));

        if (c.activity.length) {
            this._section.addMenuItem(sectionHeader('ACTIVITY', c.olderActivity ? `latest ${c.activity.length}` : ''));
            for (const e of c.activity) {
                const mi = staticItem('tt-log');
                mi.add_child(label(e.date, 'tt-log-date tt-muted', {y_align: Clutter.ActorAlign.START}));
                const col2 = new St.BoxLayout({vertical: true, x_expand: true});
                col2.add_child(label(e.text, 'tt-body', {wrap: true}));
                if (e.actor)
                    col2.add_child(label(agentOf(e.actor), 'tt-agent'));
                mi.add_child(col2);
                this._section.addMenuItem(mi);
            }
            if (c.olderActivity)
                this._section.addMenuItem(notice(`+ ${c.olderActivity} earlier, in the file`));
        }

        if (c.files.length) {
            this._section.addMenuItem(sectionHeader('FILES TOUCHED', String(c.files.length)));
            const shown = c.files.slice(0, MAX_FILES);
            const more = c.files.length - shown.length;
            this._section.addMenuItem(textBlock(shown.join('\n') + (more ? `\n+ ${more} more` : ''), 'tt-mono'));
        }
        if (c.commits.length) {
            this._section.addMenuItem(sectionHeader('COMMITS', String(c.commits.length)));
            this._section.addMenuItem(textBlock(c.commits.join('\n'), 'tt-mono'));
        }
    }
});
