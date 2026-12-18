// tt progress: watches the tt data repo (~/.task-tracker, or $TT_HOME) and
// re-reads `tt status --json --all` whenever it changes (every tt write is a
// git commit there), then redraws the top-bar item and raises toasts.

import GLib from 'gi://GLib';
import Gio from 'gi://Gio';

import * as Main from 'resource:///org/gnome/shell/ui/main.js';
import * as MessageTray from 'resource:///org/gnome/shell/ui/messageTray.js';
import {Extension} from 'resource:///org/gnome/shell/extensions/extension.js';

import {TtIndicator} from './indicator.js';
import {events} from './lib/model.js';

const DEBOUNCE_MS = 400;
const TICK_SECONDS = 60; // "12m ago" labels, and a fallback if a change was missed
const RUN_TIMEOUT_MS = 10000;

Gio._promisify(Gio.Subprocess.prototype, 'communicate_utf8_async');

function dataRoot() {
    return GLib.getenv('TT_HOME') || GLib.build_filenamev([GLib.get_home_dir(), '.task-tracker']);
}

function ttBinary() {
    return GLib.find_program_in_path('tt') ||
        GLib.build_filenamev([GLib.get_home_dir(), '.local', 'bin', 'tt']);
}

export default class TtProgressExtension extends Extension {
    enable() {
        this._snapshot = null;
        this._running = false;
        this._again = false;
        this._cancellable = new Gio.Cancellable();
        this._indicator = new TtIndicator({
            onOpen: path => this._openFile(path),
            onRefresh: () => this._refresh(),
            fetchItem: id => this._runTt(['show', id, '--json']),
        });
        Main.panel.addToStatusArea(this.uuid, this._indicator);

        this._monitors = [];
        // .git/index and the branch ref change on every commit; watch both
        // folders so a missing one (no commits yet) still leaves one working.
        for (const rel of ['.git', '.git/refs/heads']) {
            const dir = Gio.File.new_for_path(GLib.build_filenamev([dataRoot(), rel]));
            try {
                const m = dir.monitor_directory(Gio.FileMonitorFlags.NONE, null);
                m.connect('changed', () => this._schedule());
                this._monitors.push(m);
            } catch (e) {
                console.warn(`tt-progress: cannot watch ${dir.get_path()}: ${e.message}`);
            }
        }
        this._tickId = GLib.timeout_add_seconds(GLib.PRIORITY_DEFAULT, TICK_SECONDS, () => {
            this._refresh();
            return GLib.SOURCE_CONTINUE;
        });
        this._refresh();
    }

    disable() {
        for (const m of this._monitors ?? [])
            m.cancel();
        this._monitors = null;
        if (this._debounceId)
            GLib.source_remove(this._debounceId);
        this._debounceId = 0;
        if (this._tickId)
            GLib.source_remove(this._tickId);
        this._tickId = 0;
        this._cancellable?.cancel();
        this._cancellable = null;
        this._source?.destroy(MessageTray.NotificationDestroyedReason.SOURCE_CLOSED);
        this._source = null;
        this._indicator?.destroy();
        this._indicator = null;
        this._snapshot = null;
    }

    // A commit touches several files: wait for the burst to settle.
    _schedule() {
        if (this._debounceId)
            GLib.source_remove(this._debounceId);
        this._debounceId = GLib.timeout_add(GLib.PRIORITY_DEFAULT, DEBOUNCE_MS, () => {
            this._debounceId = 0;
            this._refresh();
            return GLib.SOURCE_REMOVE;
        });
    }

    async _refresh() {
        if (this._running) {
            this._again = true;
            return;
        }
        this._running = true;
        try {
            const snap = await this._read();
            if (!this._indicator)
                return;
            for (const ev of events(this._snapshot, snap))
                this._notify(ev);
            this._snapshot = snap;
            this._indicator.update(snap, '');
        } catch (e) {
            this._indicator?.update(this._snapshot, e.message);
        } finally {
            this._running = false;
            if (this._again && this._indicator) {
                this._again = false;
                this._refresh();
            }
        }
    }

    _read() {
        return this._runTt(['status', '--json', '--all']);
    }

    // Runs tt with args and parses its JSON; rejects with tt's last stderr line.
    async _runTt(args) {
        const cancellable = this._cancellable;
        if (!cancellable || cancellable.is_cancelled())
            throw new Error('disabled');
        const proc = Gio.Subprocess.new([ttBinary(), ...args],
            Gio.SubprocessFlags.STDOUT_PIPE | Gio.SubprocessFlags.STDERR_PIPE);
        const timer = GLib.timeout_add(GLib.PRIORITY_DEFAULT, RUN_TIMEOUT_MS, () => {
            proc.force_exit();
            return GLib.SOURCE_REMOVE;
        });
        try {
            const [out, err] = await proc.communicate_utf8_async(null, cancellable);
            if (!proc.get_successful())
                throw new Error((err || `tt ${args[0]} failed`).trim().split('\n').pop());
            return JSON.parse(out);
        } finally {
            GLib.source_remove(timer);
        }
    }

    _ensureSource() {
        if (this._source)
            return this._source;
        const source = new MessageTray.Source({
            title: 'tt',
            icon: new Gio.ThemedIcon({name: 'checkbox-checked-symbolic'}),
        });
        source.connect('destroy', () => {
            if (this._source === source)
                this._source = null;
        });
        Main.messageTray.add(source);
        this._source = source;
        return source;
    }

    _notify(ev) {
        const what = ev.type === 'epic' ? 'Feature' : 'Task';
        const title = ev.kind === 'finished'
            ? `${what} done: ${ev.id}`
            : `${ev.agent} took over ${ev.id}`;
        const body = ev.kind === 'finished'
            ? [ev.title, ev.agent && `by ${ev.agent}`].filter(Boolean).join('  ·  ')
            : `${ev.title}  ·  was ${ev.from}'s`;
        const n = new MessageTray.Notification({
            source: this._ensureSource(),
            title,
            body,
            gicon: new Gio.ThemedIcon({name: ev.kind === 'finished' ? 'object-select-symbolic' : 'dialog-warning-symbolic'}),
        });
        // read by notif-style when it is installed
        n.notifStyleKind = ev.kind === 'finished' ? 'success' : '';
        n.connect('activated', () => this._indicator?.showItem(ev.id));
        n.source.addNotification(n);
    }

    _openFile(path) {
        if (!path)
            return;
        try {
            Gio.AppInfo.launch_default_for_uri(Gio.File.new_for_path(path).get_uri(),
                global.create_app_launch_context(0, -1));
        } catch (e) {
            console.warn(`tt-progress: cannot open ${path}: ${e.message}`);
        }
    }
}
