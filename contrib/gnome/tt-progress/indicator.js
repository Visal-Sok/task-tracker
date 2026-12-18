// Top-bar item and its menu.
//
// Top bar: a check-box icon, plus the number of tasks being worked on when
// there are any. Menu (560 px, roomy two-line rows, titles wrap): WORKING NOW
// (claimed tasks: agent, how long, which feature), FEATURES (open epics with
// a progress bar), RECENTLY FINISHED (last 5). Clicking a row opens its
// markdown file. Read-only.

import Clutter from 'gi://Clutter';
import GLib from 'gi://GLib';
import GObject from 'gi://GObject';
import Pango from 'gi://Pango';
import St from 'gi://St';

import * as Main from 'resource:///org/gnome/shell/ui/main.js';
import * as PanelMenu from 'resource:///org/gnome/shell/ui/panelMenu.js';
import * as PopupMenu from 'resource:///org/gnome/shell/ui/popupMenu.js';

import {agentOf, ago, fraction, menuModel, panelText} from './lib/model.js';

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

function notice(text) {
    const mi = staticItem('tt-notice');
    mi.add_child(label(text, 'tt-muted', {wrap: true, x_expand: true}));
    return mi;
}

const join = parts => parts.filter(Boolean).join('  ·  ');

export const TtIndicator = GObject.registerClass(
class TtIndicator extends PanelMenu.Button {
    /**
     * @param {object} handlers
     * @param {function(string): void} handlers.onOpen - open an item's file
     * @param {function(): void} handlers.onRefresh - read tt again now
     */
    _init({onOpen, onRefresh}) {
        super._init(0.5, 'tt progress', false);
        this._onOpen = onOpen;
        this._snapshot = null;
        this._error = '';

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
        const refresh = new St.Button({
            style_class: 'tt-btn', can_focus: true, y_align: Clutter.ActorAlign.CENTER,
            child: new St.Icon({icon_name: 'view-refresh-symbolic', style_class: 'tt-btn-icon'}),
        });
        refresh.connect('clicked', () => onRefresh());
        head.add_child(refresh);
        this.menu.addMenuItem(head);

        this._section = new PopupMenu.PopupMenuSection();
        this.menu.addMenuItem(this._section);

        this.menu.connect('open-state-changed', (_m, open) => {
            if (open)
                this._render();
        });
        this._syncStyle();
        this._styleId = St.Settings.get().connect('notify::color-scheme', () => this._syncStyle());
        this.connect('destroy', () => St.Settings.get().disconnect(this._styleId));
        this.update(null, '');
    }

    /**
     * @param {object|null} snapshot - `tt status --json` output
     * @param {string} error - why the last read failed ('' when it worked)
     */
    update(snapshot, error) {
        this._snapshot = snapshot;
        this._error = error;
        const text = panelText(snapshot);
        this._count.text = text;
        this._count.visible = text !== '';
        if (this.menu.isOpen)
            this._render();
    }

    _syncStyle() {
        const variant = typeof Main.getStyleVariant === 'function' ? Main.getStyleVariant() : '';
        const dark = variant ? variant === 'dark' : St.Settings.get().color_scheme === St.SystemColorScheme.PREFER_DARK;
        this.menu.actor.remove_style_class_name(dark ? 'tt-light' : 'tt-dark');
        this.menu.actor.add_style_class_name(dark ? 'tt-dark' : 'tt-light');
    }

    _render() {
        this._section.removeAll();
        const now = GLib.get_real_time() / 1000;
        const m = menuModel(this._snapshot);
        const snap = this._snapshot;
        this._summary.text = snap
            ? join([`${m.working.length} in progress`, `${m.todo} to do`, snap.projects.join(', ')])
            : '';

        if (this._error) {
            const mi = staticItem('tt-trouble');
            mi.add_child(label(`Can't read tt: ${this._error}`, 'tt-trouble-text', {wrap: true, x_expand: true}));
            this._section.addMenuItem(mi);
        }
        if (!snap) {
            if (!this._error)
                this._section.addMenuItem(notice('Loading…'));
            return;
        }

        this._section.addMenuItem(sectionHeader('WORKING NOW', m.working.length ? String(m.working.length) : ''));
        if (m.working.length === 0)
            this._section.addMenuItem(notice('Nobody is working on anything right now.'));
        for (const it of m.working)
            this._section.addMenuItem(this._workingRow(it, now));

        if (m.features.length) {
            this._section.addMenuItem(sectionHeader('FEATURES', String(m.features.length + m.moreFeatures)));
            for (const ep of m.features)
                this._section.addMenuItem(this._featureRow(ep));
            if (m.moreFeatures)
                this._section.addMenuItem(notice(`+ ${m.moreFeatures} more: tt epics`));
        }

        if (m.recent.length) {
            this._section.addMenuItem(sectionHeader('RECENTLY FINISHED', ''));
            for (const it of m.recent)
                this._section.addMenuItem(this._recentRow(it));
        }
        this._section.addMenuItem(staticItem('tt-bottom'));
    }

    _row(path, glyphClass) {
        const mi = new PopupMenu.PopupBaseMenuItem({style_class: 'tt-row'});
        hideOrnament(mi);
        mi.add_child(new St.Widget({style_class: `tt-glyph ${glyphClass}`, y_align: Clutter.ActorAlign.START}));
        const box = new St.BoxLayout({vertical: true, x_expand: true, style_class: 'tt-row-text'});
        mi.add_child(box);
        mi.connect('activate', () => this._onOpen(path));
        return [mi, box];
    }

    _workingRow(it, now) {
        const [mi, box] = this._row(it.path, 'tt-glyph-doing');
        box.add_child(label(it.title, 'tt-title', {wrap: true}));
        const meta = new St.BoxLayout({style_class: 'tt-meta'});
        meta.add_child(label(it.id, 'tt-id'));
        meta.add_child(label(agentOf(it.claimed_by) || 'unclaimed', 'tt-agent'));
        meta.add_child(label(join([ago(it.claimed_at, now), it.epic_title]), 'tt-muted', {x_expand: true}));
        box.add_child(meta);
        return mi;
    }

    _featureRow(ep) {
        const [mi, box] = this._row(ep.path, ep.active > 0 ? 'tt-glyph-doing' : 'tt-glyph-epic');
        const top = new St.BoxLayout({});
        top.add_child(label(ep.title, 'tt-title', {wrap: true, x_expand: true}));
        top.add_child(label(`${ep.done}/${ep.total}`, 'tt-ratio'));
        box.add_child(top);

        // default fixed layout: the fill sits at x = 0 and only its width changes
        const track = new St.Widget({style_class: 'tt-track', x_expand: true});
        const fill = new St.Widget({style_class: 'tt-fill'});
        track.add_child(fill);
        const frac = fraction(ep);
        track.connect('notify::width', () => {
            fill.width = Math.round(track.width * frac);
        });
        box.add_child(track);

        const left = ep.total - ep.done;
        box.add_child(label(join([
            ep.id,
            ep.active ? `${ep.active} in progress` : '',
            ep.total === 0 ? 'no tasks yet' : left > 0 ? `${left} left` : 'all tasks done',
        ]), 'tt-muted'));
        return mi;
    }

    _recentRow(it) {
        const [mi, box] = this._row(it.path, 'tt-glyph-done');
        box.add_child(label(it.title, 'tt-title tt-title-done', {wrap: true}));
        box.add_child(label(join([it.id, it.type === 'epic' ? 'feature' : it.epic_title, it.finished]), 'tt-muted'));
        return mi;
    }
});
