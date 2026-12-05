// lvt-fx:editor="<action>": the text editor of Editing mode (#304).
//
// The host is the `.code` element with contenteditable="plaintext-only". Each
// line is one server-rendered row:
//
//   <div class="line-row" data-key="<line id>" lvt-guard>
//     <span class="gutter" contenteditable="false"></span>
//     <span class="content">the line's text</span>
//   </div>
//
// The browser types characters inside one line. Every edit that changes which
// rows exist (Enter, a delete at a line edge or across lines, paste, undo) is
// cancelled and made here, so the DOM stays one row per line. Edits go to the
// server as ops that name lines by id; a line this handler creates gets an id
// it picks, and the server keeps that id.
//
// The server highlights the text and sends the rows back. Two rules keep typed
// text safe from those renders, both through the client's `lvt:before-update`:
//   - a row keeps its text while it holds text the server has not confirmed;
//   - the host keeps its rows while a structural op is not confirmed, so a
//     render that left before the op landed cannot delete the new line.

type SendFn = (message: { action: string; data: Record<string, unknown> }) => void;

import { runeLen } from "./directives";
import { Command, Options, Pos, commands, enter, indentUnit, link, move, outdent, pairs, selected, tab, wrap } from "./editor-commands";

export interface EditOp {
  seq: number;
  set?: string;
  text?: string;
  /** What the editor last saw the server hold for the line: lets the server
   *  tell that another writer changed it in between. */
  was?: string;
  insert?: { id: string; text: string }[];
  after?: string;
  remove?: string[];
}


type SnapLine = [id: string, text: string];

interface Snapshot {
  lines: SnapLine[];
  caret: Point | null;
}

interface Point {
  id: string;
  col: number;
}

// A selection as line ids and columns, so it can be put back after a render
// replaced the nodes it pointed into.
interface SavedSelection {
  anchor: Point;
  focus: Point;
}

interface EditorEntry {
  action: string;
  updateSend: (send: SendFn) => void;
  sync: () => void;
  cleanup: () => void;
}

const SEND_DELAY_MS = 150;
const UNDO_LIMIT = 500;
const TYPING_RUN_MS = 1000;

const armed = new Map<HTMLElement, EditorEntry>();

function contentOf(row: Element): HTMLElement {
  return row.querySelector<HTMLElement>(":scope > .content")!;
}

function textOf(row: Element): string {
  return contentOf(row).textContent ?? "";
}

function idOf(row: Element): string {
  return row.getAttribute("data-key") ?? "";
}

// An empty line is an empty .content, with no <br> placeholder: Chrome types a
// character in front of such a <br> into the next row. The element is a flex
// item with a minimum height (prereview.css), which is enough to hold the caret.
function setText(row: Element, text: string): void {
  contentOf(row).textContent = text;
}

function attachEditor(host: HTMLElement, action: string, initialSend: SendFn): EditorEntry {
  let send = initialSend;
  const nonce = Math.random().toString(36).slice(2, 6);
  let nextLine = 0;
  // The server's ack for this tab counts from where the host's data-ack is, so
  // the ops of this editor continue from there.
  let seq = Number(host.getAttribute("data-ack") ?? 0) || 0;
  // Local state the server has not been told yet.
  const dirty = new Set<string>(); // rows whose text changed
  const created = new Set<string>(); // rows this handler made
  let removed: string[] = []; // server rows this handler deleted
  // Sent, not yet confirmed: the last seq that touched each row, and the last
  // seq that changed the row list.
  const inflight = new Map<string, number>();
  let structSeq = 0;
  let ack = seq;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let composing = false;
  let selectionToRestore: SavedSelection | null = null;
  // The lines of the last snapshot by id: a new snapshot shares every line that
  // did not change, so 500 undo steps do not hold 500 copies of the file.
  let lastSnapLines = new Map<string, SnapLine>();
  const undoStack: Snapshot[] = [];
  const redoStack: Snapshot[] = [];
  let lastTyped = { at: 0, id: "" };
  // Where the browser was asked to insert the text of the input under way.
  let intended: Point | null = null;
  // The text the server holds for each line, as far as this editor knows: what
  // it rendered, or what the editor last sent.
  const serverText = new Map<string, string>();
  // One undo step per render that changes text the reviewer did not type, so
  // Undo also takes back another writer's change.
  let serverChangeNoted = false;
  let writes = host.getAttribute("data-writes") ?? "0";

  const rows = (): HTMLElement[] =>
    Array.from(host.querySelectorAll<HTMLElement>(":scope > .line-row"));
  for (const row of rows()) serverText.set(idOf(row), textOf(row));

  function makeRow(id: string, text: string): HTMLElement {
    const row = document.createElement("div");
    row.className = "line-row";
    row.setAttribute("data-key", id);
    row.setAttribute("lvt-guard", "");
    const gutter = document.createElement("span");
    gutter.className = "gutter";
    gutter.contentEditable = "false";
    const content = document.createElement("span");
    content.className = "content";
    row.append(gutter, content);
    setText(row, text);
    return row;
  }

  // Maps a DOM point to a row index and a column. A point outside any line's
  // text (the gutter, a card, the host itself) snaps to the nearest line edge.
  function pos(node: Node, off: number, all: HTMLElement[]): Pos | null {
    if (node === host) {
      const kids = Array.from(host.childNodes);
      for (let k = Math.min(off, kids.length - 1); k >= 0; k--) {
        const i = all.indexOf(kids[k] as HTMLElement);
        if (i >= 0) return k < off ? { i, col: textOf(all[i]).length } : { i, col: 0 };
      }
      return all.length ? { i: 0, col: 0 } : null;
    }
    const el = node.nodeType === Node.ELEMENT_NODE ? (node as Element) : node.parentElement;
    const row = el?.closest<HTMLElement>(".line-row");
    if (!row || row.parentElement !== host) return null;
    const i = all.indexOf(row);
    const c = contentOf(row);
    if (node !== c && !c.contains(node)) {
      return { i, col: node === row && off >= 2 ? textOf(row).length : 0 };
    }
    const r = document.createRange();
    r.selectNodeContents(c);
    r.setEnd(node, off);
    return { i, col: r.toString().length };
  }

  // The DOM point for a column of a row's text.
  function locate(row: Element, col: number): [Node, number] {
    const c = contentOf(row);
    const walker = document.createTreeWalker(c, NodeFilter.SHOW_TEXT);
    let target: [Node, number] = [c, 0];
    let left = col;
    for (let n = walker.nextNode(); n; n = walker.nextNode()) {
      const len = (n as Text).length;
      target = [n, Math.min(left, len)];
      if (left <= len) break;
      left -= len;
    }
    return target;
  }

  function setCaret(row: Element, col: number): void {
    const sel = document.getSelection();
    if (!sel) return;
    const [node, off] = locate(row, col);
    sel.setBaseAndExtent(node, off, node, off);
  }

  function savedSelection(): SavedSelection | null {
    const sel = document.getSelection();
    if (!sel || !sel.rangeCount || !host.contains(sel.anchorNode) || !host.contains(sel.focusNode)) return null;
    const all = rows();
    const a = pos(sel.anchorNode!, sel.anchorOffset, all);
    const f = pos(sel.focusNode!, sel.focusOffset, all);
    if (!a || !f) return null;
    return { anchor: { id: idOf(all[a.i]), col: a.col }, focus: { id: idOf(all[f.i]), col: f.col } };
  }

  const samePoint = (x: Point, y: Point) => x.id === y.id && x.col === y.col;

  function caret(): Point | null {
    const sel = document.getSelection();
    if (!sel || !sel.rangeCount || !host.contains(sel.focusNode)) return null;
    const all = rows();
    const p = pos(sel.focusNode!, sel.focusOffset, all);
    return p ? { id: idOf(all[p.i]), col: p.col } : null;
  }

  // Records a change of the row list against what the server holds.
  function noteStructure(before: string[], after: string[]): void {
    const afterSet = new Set(after);
    const beforeSet = new Set(before);
    for (const id of before) {
      if (afterSet.has(id)) continue;
      dirty.delete(id);
      if (!created.delete(id)) removed.push(id);
    }
    for (const id of after) {
      if (beforeSet.has(id)) continue;
      const k = removed.indexOf(id);
      if (k >= 0) {
        // Back before its removal was sent: the server still has the line.
        removed.splice(k, 1);
        dirty.add(id);
      } else {
        created.add(id);
      }
    }
  }

  // Replaces the text from a to b with text. This is the one edit that changes
  // the row list.
  function replace(a: Pos, b: Pos, text: string): void {
    const all = rows();
    const before = all.map(idOf);
    const head = textOf(all[a.i]).slice(0, a.col);
    const tail = textOf(all[b.i]).slice(b.col);
    const lines = (head + text + tail).split("\n");
    if (lines.length === b.i - a.i + 1 && lines.length > 1) {
      // As many lines as before: each keeps its row and its id, so a comment
      // on a line that is only indented stays on it.
      lines.forEach((line, k) => {
        const row = all[a.i + k];
        if (line === textOf(row)) return;
        setText(row, line);
        dirty.add(idOf(row));
      });
      setCaret(all[b.i], lines[lines.length - 1].length - tail.length);
      return;
    }
    if (lines[0] !== textOf(all[a.i])) {
      setText(all[a.i], lines[0]);
      dirty.add(idOf(all[a.i]));
    }
    for (let k = a.i + 1; k <= b.i; k++) all[k].remove();
    let last: HTMLElement = all[a.i];
    for (let k = 1; k < lines.length; k++) {
      const row = makeRow(`${nonce}-${++nextLine}`, lines[k]);
      last.after(row);
      last = row;
    }
    noteStructure(before, rows().map(idOf));
    setCaret(last, lines[lines.length - 1].length - tail.length);
  }

  function snapshot(): Snapshot {
    const next = new Map<string, SnapLine>();
    const lines = rows().map((r) => {
      const id = idOf(r);
      const text = textOf(r);
      const prev = lastSnapLines.get(id);
      const line: SnapLine = prev && prev[1] === text ? prev : [id, text];
      next.set(id, line);
      return line;
    });
    lastSnapLines = next;
    return { lines, caret: caret() };
  }

  function pushUndo(): void {
    undoStack.push(snapshot());
    if (undoStack.length > UNDO_LIMIT) undoStack.shift();
    redoStack.length = 0;
  }

  function restore(snap: Snapshot): void {
    const all = rows();
    const before = all.map(idOf);
    const byId = new Map(all.map((r) => [idOf(r), r]));
    const keep = new Set(snap.lines.map(([id]) => id));
    for (const r of all) if (!keep.has(idOf(r))) r.remove();
    let prev: HTMLElement | null = null;
    for (const [id, text] of snap.lines) {
      let row = byId.get(id);
      if (!row) {
        row = makeRow(id, text);
      } else if (textOf(row) !== text) {
        setText(row, text);
        dirty.add(id);
      }
      const want: Element | null = prev ? prev.nextElementSibling : rows()[0] ?? null;
      if (want !== row) {
        if (prev) prev.after(row);
        else host.prepend(row);
      }
      prev = row;
    }
    noteStructure(before, rows().map(idOf));
    const target = snap.caret && rows().find((r) => idOf(r) === snap.caret!.id);
    if (target) setCaret(target, snap.caret!.col);
  }

  function undo(from: Snapshot[], to: Snapshot[]): void {
    const snap = from.pop();
    if (!snap) return;
    to.push(snapshot());
    restore(snap);
    lastTyped = { at: 0, id: "" };
    flush();
  }

  function schedule(): void {
    clearTimeout(timer);
    timer = setTimeout(flush, SEND_DELAY_MS);
  }

  // Sends what changed since the last send, as ops in the order the server
  // must apply them: removals, then new lines, then text.
  function flush(): void {
    clearTimeout(timer);
    timer = undefined;
    const ops: EditOp[] = [];
    if (removed.length) {
      ops.push({ seq: ++seq, remove: removed });
      removed = [];
      structSeq = seq;
    }
    const all = rows();
    if (created.size) {
      let run: { id: string; text: string }[] = [];
      let after = "";
      const close = () => {
        if (!run.length) return;
        ops.push({ seq: ++seq, insert: run, after });
        for (const line of run) {
          inflight.set(line.id, seq);
          serverText.set(line.id, line.text);
        }
        structSeq = seq;
        run = [];
      };
      for (const row of all) {
        const id = idOf(row);
        if (created.has(id)) {
          run.push({ id, text: textOf(row) });
          dirty.delete(id);
        } else {
          close();
          after = id;
        }
      }
      close();
      created.clear();
    }
    if (dirty.size) {
      const byId = new Map(all.map((r) => [idOf(r), r]));
      for (const id of dirty) {
        const row = byId.get(id);
        if (!row) continue;
        const text = textOf(row);
        const was = serverText.get(id);
        ops.push(was === undefined ? { seq: ++seq, set: id, text } : { seq: ++seq, set: id, text, was });
        serverText.set(id, text);
        inflight.set(id, seq);
      }
      dirty.clear();
    }
    if (!ops.length) return;
    send({ action, data: { path: host.getAttribute("data-path") ?? "", ops } });
  }

  function settle(newAck: number): void {
    if (!(newAck > ack)) return;
    ack = newAck;
    for (const [id, s] of inflight) if (s <= ack) inflight.delete(id);
  }

  const structurePending = () => created.size > 0 || removed.length > 0 || structSeq > ack;
  const rowPending = (id: string) => dirty.has(id) || created.has(id) || inflight.has(id);

  function editRange(e: InputEvent): { a: Pos; b: Pos; collapsed: boolean } | null {
    const targets = typeof e.getTargetRanges === "function" ? e.getTargetRanges() : [];
    let r: AbstractRange | undefined = targets[0];
    if (!r) {
      // Desktop Chromium gives no target ranges here; the selection is the range.
      const sel = document.getSelection();
      if (!sel || !sel.rangeCount) return null;
      r = sel.getRangeAt(0);
    }
    const all = rows();
    const a = pos(r.startContainer, r.startOffset, all);
    const b = pos(r.endContainer, r.endOffset, all);
    if (!a || !b) return null;
    return { a, b, collapsed: a.i === b.i && a.col === b.col };
  }

  function structural(e: InputEvent, a: Pos, b: Pos, text: string): void {
    e.preventDefault();
    if (!e.cancelable) return;
    change(a, b, text);
  }

  // One edit made by the handler, not the browser: its own undo step, sent at
  // once.
  function change(a: Pos, b: Pos, text: string): void {
    pushUndo();
    lastTyped = { at: 0, id: "" };
    replace(a, b, text);
    flush();
  }

  // ---- Keys and toolbar ----

  const markdown = () => /\.(md|markdown)$/i.test(host.getAttribute("data-path") ?? "");

  function options(lines: string[]): Options {
    const path = host.getAttribute("data-path") ?? "";
    const tabs = /\.go$|(^|\/)makefile$|\.mk$/i.test(path);
    return {
      // Read only by Tab and outdent, so Enter does not scan the file for it.
      get indent() {
        return indentUnit(lines, tabs ? "\t" : "  ");
      },
      markdown: markdown(),
    };
  }

  // Runs a command on the selection. False when the selection is not in the
  // text or the command has nothing to change.
  function runCommand(cmd: Command, range?: { a: Pos; b: Pos }): boolean {
    const all = rows();
    let sel = range;
    if (!sel) {
      const live = document.getSelection();
      if (!live || !live.rangeCount || !host.contains(live.anchorNode)) return false;
      const r = live.getRangeAt(0);
      const a = pos(r.startContainer, r.startOffset, all);
      const b = pos(r.endContainer, r.endOffset, all);
      if (!a || !b) return false;
      sel = { a, b };
    }
    const lines = all.map(textOf);
    const ch = cmd(lines, sel, options(lines));
    if (!ch) return false;
    change(ch.from, ch.to, ch.text);
    const now = rows();
    const [an, ao] = locate(now[ch.sel.a.i], ch.sel.a.col);
    const [bn, bo] = locate(now[ch.sel.b.i], ch.sel.b.col);
    document.getSelection()?.setBaseAndExtent(an, ao, bn, bo);
    return true;
  }

  const modOf = (e: KeyboardEvent) => (e.metaKey || e.ctrlKey) && !e.altKey;

  // The key chords that run a command. Markdown ones act in Markdown files only.
  function commandFor(e: KeyboardEvent): Command | null {
    const mod = modOf(e);
    if (e.key === "Tab" && !mod && !e.altKey) return e.shiftKey ? outdent : tab;
    if (e.altKey && !e.metaKey && !e.ctrlKey && !e.shiftKey) {
      if (e.key === "ArrowUp") return move(-1);
      if (e.key === "ArrowDown") return move(1);
    }
    if (!mod || e.shiftKey || !markdown()) return null;
    const name = { b: "bold", i: "italic", e: "code", k: "link" }[e.key.toLowerCase()];
    return name ? commands[name] : null;
  }

  // Esc then Tab leaves the editor: Tab alone indents, so the keyboard needs
  // another way out.
  let escaped = false;

  // Moves the focus to the next control after the editor, or the one before it.
  function leave(back: boolean): void {
    const all = Array.from(
      document.querySelectorAll<HTMLElement>('a[href], button:not([disabled]), input:not([type="hidden"]):not([disabled]), select, textarea, [tabindex]:not([tabindex="-1"])')
    ).filter((el) => !host.contains(el) && el.getClientRects().length > 0);
    const after = (el: Element) => !!(host.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_FOLLOWING);
    const next = back ? all.filter((el) => !after(el)).pop() : all.find(after);
    if (next) next.focus();
    else host.blur();
  }

  // The toolbar sits outside the host, under the file header. A button acts on
  // pointerdown and cancels it, so the selection (and a phone's keyboard) stay.
  function onToolbarPointerDown(e: Event): void {
    const item = e.target instanceof Element ? e.target.closest<HTMLElement>(".edit-toolbar [data-editor-cmd]") : null;
    if (!item) return;
    const name = item.dataset.editorCmd ?? "";
    const cmd = commands[name];
    if (!cmd && name !== "undo" && name !== "redo") return;
    e.preventDefault();
    if (locked()) return;
    if (name === "undo") undo(undoStack, redoStack);
    else if (name === "redo") undo(redoStack, undoStack);
    else runCommand(cmd);
  }

  // A card inside a row holds its own inputs (a reply box). Their events bubble
  // through the host; only the editable text itself is this handler's.
  const ownEvent = (e: Event) => e.target === host;

  // The server locks the editor while the agent has the turn (data-locked).
  const locked = () => host.hasAttribute("data-locked");

  function onBeforeInput(e: InputEvent): void {
    if (!ownEvent(e)) return;
    if (locked()) return e.preventDefault();
    const t = e.inputType;
    if (t === "historyUndo") {
      e.preventDefault();
      return undo(undoStack, redoStack);
    }
    if (t === "historyRedo") {
      e.preventDefault();
      return undo(redoStack, undoStack);
    }
    const rg = editRange(e);
    if (!rg) return;
    const { a, b } = rg;
    const spans = a.i !== b.i;
    if (t === "insertParagraph" || t === "insertLineBreak") {
      e.preventDefault();
      if (e.cancelable) runCommand(enter, { a, b });
      return;
    }
    if (t === "insertFromPaste" || t === "insertFromDrop") {
      const raw = e.dataTransfer ? e.dataTransfer.getData("text/plain") : "";
      // A URL pasted over selected words in Markdown makes them a link.
      if (markdown() && !rg.collapsed && !spans && /^https?:\/\/\S+$/.test(raw.trim()) && e.cancelable) {
        e.preventDefault();
        runCommand(link(raw.trim()), { a, b });
        return;
      }
      return structural(e, a, b, raw.replace(/\r\n?/g, "\n"));
    }
    // An opening bracket or quote typed over a selection wraps it.
    if (t === "insertText" && !rg.collapsed && e.data && pairs[e.data] && e.cancelable) {
      e.preventDefault();
      runCommand(wrap(e.data, pairs[e.data], false), { a, b });
      return;
    }
    const all = rows();
    if (t.startsWith("delete")) {
      // iOS reports a Backspace at a line start as a range that begins at the
      // end of the line above, so a delete can arrive spanning rows.
      if (spans) return structural(e, a, b, "");
      if (!rg.collapsed) return typed(a.i, all);
      if (t === "deleteContentBackward" && a.col === 0 && a.i > 0) {
        return structural(e, { i: a.i - 1, col: textOf(all[a.i - 1]).length }, a, "");
      }
      if (t === "deleteContentForward" && a.col === textOf(all[a.i]).length && a.i < all.length - 1) {
        return structural(e, a, { i: a.i + 1, col: 0 }, "");
      }
      return typed(a.i, all);
    }
    if (spans) return structural(e, a, b, e.data ?? "");
    typed(a.i, all, rg.collapsed ? a.col : -1);
  }

  // The browser is about to change the text of one line. A run of typing in
  // one line is one undo step.
  function typed(i: number, all: HTMLElement[], col = -1): void {
    const id = idOf(all[i]);
    intended = col >= 0 ? { id, col } : null;
    const now = Date.now();
    if (lastTyped.id !== id || now - lastTyped.at > TYPING_RUN_MS) pushUndo();
    lastTyped = { at: now, id };
  }

  // The browser sometimes puts typed text in a new node beside a line's text
  // element, at the start of the row, although the caret was inside the text
  // (seen in Chrome, for a line that is one plain text node). Text there is in
  // no line, so it would never reach the file. Put it into the line at the
  // column the typing was aimed at (intended, from beforeinput), or in document
  // order when that is not known.
  function foldStrayText(row: HTMLElement): void {
    const stray = Array.from(row.childNodes).filter(
      (n) => !(n instanceof HTMLElement && n.matches(".gutter, .content, .edit-cards"))
    );
    if (!stray.length) return;
    const strayText = stray.map((n) => n.textContent ?? "").join("");
    const own = textOf(row);
    let col = stray[0].compareDocumentPosition(contentOf(row)) & Node.DOCUMENT_POSITION_FOLLOWING ? 0 : own.length;
    if (intended && intended.id === idOf(row)) col = Math.min(intended.col, own.length);
    // Loud on purpose: the cause is not known, and a repair that says nothing
    // would also hide a caret that this handler itself left outside the text.
    console.warn(
      `lvt-fx:editor: folded ${strayText.length} stray character(s) into line ${idOf(row)} at column ${col}` +
        ` (${intended && intended.id === idOf(row) ? "the typed column" : "document order"})`
    );
    for (const n of stray) n.remove();
    setText(row, own.slice(0, col) + strayText + own.slice(col));
    setCaret(row, col + strayText.length);
  }

  function onInput(e: Event): void {
    if (!ownEvent(e)) return;
    const focus = document.getSelection()?.focusNode;
    const at = focus instanceof Element ? focus : focus?.parentElement;
    const row = at?.closest<HTMLElement>(".line-row");
    if (row && row.parentElement === host) foldStrayText(row);
    intended = null;
    const c = caret();
    if (c) dirty.add(c.id);
    schedule();
  }

  function onKeyDown(e: KeyboardEvent): void {
    // Esc may close the editor (twice leaves Editing mode). Send what is typed
    // first: this listener runs before the page's Esc binding sends its action.
    const wasEscaped = escaped;
    escaped = e.key === "Escape";
    if (e.key === "Escape") return flush();
    if (!ownEvent(e)) return;
    hideMenu();
    const mod = modOf(e);
    // Mod+Shift+M: comment on the selection, or on the caret's line. It works
    // while the editor is locked too: a comment is not an edit.
    if (mod && e.shiftKey && e.key.toLowerCase() === "m") {
      e.preventDefault();
      return commentOn(liveTarget());
    }
    if (locked()) return;
    if (e.key === "Tab" && wasEscaped) {
      // Esc, Tab: focus moves on. The browser would type a tab here, so the
      // handler moves the focus itself.
      e.preventDefault();
      return leave(e.shiftKey);
    }
    const cmd = commandFor(e);
    if (cmd) {
      e.preventDefault();
      runCommand(cmd);
      return;
    }
    if (!mod || e.key.toLowerCase() !== "z") return;
    e.preventDefault();
    if (e.shiftKey) undo(redoStack, undoStack);
    else undo(undoStack, redoStack);
  }

  function onBeforeUpdate(e: Event): void {
    const from = e.target as HTMLElement;
    const to = (e as CustomEvent<{ to: HTMLElement }>).detail.to;
    // The render may replace or move the nodes the selection points into. Keep
    // the selection as ids and columns, from the first event of the render (the
    // host's, in a full morph: a row moved later has already lost it); sync()
    // puts it back if it moved.
    // Only while the editor has the focus: a selection can stay in the text
    // after the focus moved to a button, and putting it back would take the
    // focus back too.
    if (!selectionToRestore && document.activeElement === host) selectionToRestore = savedSelection();
    if (from === host) {
      settle(Number(to.getAttribute("data-ack") ?? 0));
      if (!structurePending()) {
        if (to.querySelectorAll(":scope > .line-row").length !== rows().length) noteServerChange();
        return;
      }
      const theirs = Array.from(to.querySelectorAll(":scope > .line-row")).map(idOf);
      const ours = rows().map(idOf);
      if (theirs.length !== ours.length || theirs.some((id, k) => id !== ours[k])) e.preventDefault();
      return;
    }
    if (from.parentElement !== host || !from.classList.contains("line-row")) return;
    const id = idOf(from);
    // caret() walks every row: ask only under a composition. A full render
    // fires this event once per row.
    const composingHere = composing && caret()?.id === id;
    const incoming = to.querySelector(":scope > .content")?.textContent ?? "";
    if (incoming === textOf(from)) {
      inflight.delete(id); // the server now holds what this row shows
    } else if (rowPending(id)) {
      e.preventDefault();
      return;
    } else {
      noteServerChange();
    }
    serverText.set(id, incoming);
    if (composingHere) {
      e.preventDefault(); // a render under a composition cancels it
      return;
    }
  }

  function noteServerChange(): void {
    if (serverChangeNoted) return;
    serverChangeNoted = true;
    pushUndo();
    lastTyped = { at: 0, id: "" }; // typing after it is a new undo step
  }

  // ---- Comment from the editor ----

  // What a comment is on: lines by id, and for a text comment its rune columns
  // and the text itself. An empty text means the whole lines.
  interface Target {
    fromId: string;
    toId: string;
    fromCol: number;
    toCol: number;
    text: string;
  }

  // The selection as a comment target, or the caret's line when nothing is
  // selected. Null when the selection is not in the editor's text.
  function liveTarget(): Target | null {
    const sel = document.getSelection();
    if (!sel || !sel.rangeCount || !host.contains(sel.anchorNode)) return null;
    const r = sel.getRangeAt(0);
    const all = rows();
    const a = pos(r.startContainer, r.startOffset, all);
    const b = pos(r.endContainer, r.endOffset, all);
    if (!a || !b) return null;
    const lines = all.map(textOf);
    return {
      fromId: idOf(all[a.i]),
      toId: idOf(all[b.i]),
      fromCol: runeLen(lines[a.i].slice(0, a.col)),
      toCol: runeLen(lines[b.i].slice(0, b.col)),
      text: selected(lines, { a, b }),
    };
  }

  // Asks the server to open the comment box for target. Typed text goes first,
  // so the server compares the selection with the text the reviewer sees.
  function commentOn(target: Target | null, shortcut?: string): void {
    if (!target) return;
    flush();
    returnTo = savedSelection();
    hideCommentButton();
    send({ action: "selectText", data: { ...target, side: "new", ...(shortcut ? { shortcut } : {}) } });
  }

  // The comment box opens under its line, which on a phone is under the
  // keyboard. The focus moves into the box, and the box comes into view. A
  // browser that refuses the focus gets the editor blurred, so the keyboard
  // closes and the next key cannot land in the file.
  function showComposer(box: HTMLElement): void {
    const input = box.querySelector<HTMLElement>("textarea");
    input?.focus({ preventScroll: true });
    if (document.activeElement !== input) host.blur();
    // The selection now belongs to the box: putting the editor's one back
    // would leave the focus in the box and the typing nowhere.
    selectionToRestore = null;
    const view = window.visualViewport;
    const top = view?.offsetTop ?? 0;
    const bottom = top + (view?.height ?? window.innerHeight);
    const r = box.getBoundingClientRect();
    if (r.top < top || r.bottom > bottom) box.scrollIntoView({ block: "start" });
  }

  // Where the caret goes back to when the comment box closes (Esc, or Save).
  let returnTo: SavedSelection | null = null;
  let composerOpen = false;

  // The right-click menu is server markup at the end of the host. A mouse
  // right-click shows it at the pointer; Shift + right-click, and a long press
  // on a touch screen, keep the browser's own menu.
  const menu = () => host.querySelector<HTMLElement>(":scope > .edit-menu");
  let menuTarget: Target | null = null;

  let menuOpen = false; // spares a scan of the host on every key and tap
  // Where the open menu sits. The menu is server markup, hidden in the
  // template, so every render closes it; sync() puts it back from this.
  let menuPlace = { sheet: false, left: "", top: "", bottom: "" };

  function placeMenu(): void {
    const m = menu();
    if (!m || !menuOpen) return;
    m.hidden = false;
    m.classList.toggle("is-sheet", menuPlace.sheet);
    m.style.left = menuPlace.left;
    m.style.top = menuPlace.top;
    m.style.bottom = menuPlace.bottom;
  }

  function hideMenu(): void {
    if (!menuOpen) return;
    menuOpen = false;
    const m = menu();
    if (!m) return;
    m.hidden = true;
    m.classList.remove("is-sheet");
    m.style.bottom = "";
  }

  // On a touch screen the Comment button opens the same menu, as a sheet where
  // the button was: Comment, then the shortcuts, each one tap. It comments on
  // the range the button was shown for, which iOS has cleared by now.
  function openSheet(): void {
    const m = menu();
    if (!m || !commentButton) return commentOn(buttonTarget);
    menuTarget = buttonTarget;
    menuPlace = { sheet: true, left: "", top: "", bottom: commentButton.style.bottom };
    menuOpen = true;
    placeMenu();
    hideCommentButton();
  }

  function onContextMenu(e: MouseEvent): void {
    const m = menu();
    const pointer = (e as PointerEvent).pointerType;
    if (!m || e.shiftKey || (pointer && pointer !== "mouse")) return;
    if (!(e.target instanceof Element) || !e.target.closest(".line-row") || e.target.closest(".edit-cards")) return;
    menuTarget = liveTarget();
    if (!menuTarget) return;
    e.preventDefault();
    const box = host.getBoundingClientRect();
    m.hidden = false; // shown first: its width is measured below
    menuOpen = true;
    menuPlace = {
      sheet: false,
      left: `${Math.min(e.clientX - box.left, box.width - m.offsetWidth - 4)}px`,
      top: `${e.clientY - box.top}px`,
      bottom: "",
    };
    placeMenu();
  }

  function onMenuPointerDown(e: Event): void {
    const item = (e.target as Element).closest<HTMLElement>("[data-editor-cmd]");
    if (!item || !menu()?.contains(item)) return;
    e.preventDefault(); // keep the selection the menu was opened for
    hideMenu();
    commentOn(menuTarget, item.dataset.shortcut);
  }

  const onDocPointerDown = (e: Event) => {
    onToolbarPointerDown(e);
    if (menuOpen && (!(e.target instanceof Node) || !menu()?.contains(e.target))) hideMenu();
  };

  // On a touch screen there is no chord and no right-click: a Comment button
  // shows at the bottom of the viewport while text is selected. It commits the
  // range it was shown for, because iOS clears the selection on the tap.
  const coarse = typeof window.matchMedia === "function" ? window.matchMedia("(pointer: coarse)") : null;
  let commentButton: HTMLButtonElement | null = null;
  let buttonTarget: Target | null = null;
  let selectionTimer: ReturnType<typeof setTimeout> | undefined;

  function hideCommentButton(): void {
    if (!commentButton) return;
    commentButton.remove();
    commentButton = null;
    window.visualViewport?.removeEventListener("resize", placeCommentButton);
    window.visualViewport?.removeEventListener("scroll", placeCommentButton);
  }

  // A fixed element is placed in the layout viewport, which a phone's keyboard
  // covers without shrinking. The button sits above the bottom of what is
  // visible, so it stays above the keyboard.
  function placeCommentButton(): void {
    const view = window.visualViewport;
    if (!commentButton || !view) return;
    const covered = Math.max(0, window.innerHeight - view.offsetTop - view.height);
    commentButton.style.bottom = `calc(${covered}px + 1.2rem)`;
  }

  function onSelectionChange(): void {
    clearTimeout(selectionTimer);
    selectionTimer = setTimeout(() => {
      const sel = document.getSelection();
      const selecting = !!coarse?.matches && !!sel && !sel.isCollapsed && host.contains(sel.anchorNode);
      const target = selecting ? liveTarget() : null;
      if (!target || !target.text) return hideCommentButton();
      if (menuOpen) return; // the sheet took the button's place
      buttonTarget = target;
      if (commentButton) return;
      const b = document.createElement("button");
      b.type = "button";
      b.className = "edit-comment-btn";
      b.textContent = "Comment";
      b.addEventListener("pointerdown", (e) => e.preventDefault());
      // A touch acts on its release inside the button: iOS can drop the click
      // after it clears the selection (#243). openSheet removes the button, so
      // the click that may follow finds nothing to do.
      b.addEventListener("pointerup", (e) => {
        const r = b.getBoundingClientRect();
        const inside = e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.top && e.clientY <= r.bottom;
        if (e.pointerType !== "mouse" && inside) openSheet();
      });
      b.addEventListener("click", openSheet);
      document.body.append(b);
      commentButton = b;
      placeCommentButton();
      window.visualViewport?.addEventListener("resize", placeCommentButton);
      window.visualViewport?.addEventListener("scroll", placeCommentButton);
    }, 150);
  }

  const onCompositionStart = (e: Event) => ownEvent(e) && (composing = true);
  const onCompositionEnd = (e: Event) => ownEvent(e) && (composing = false);
  const onDrop = (e: Event) => e.preventDefault();

  host.addEventListener("beforeinput", onBeforeInput as EventListener);
  host.addEventListener("input", onInput);
  host.addEventListener("keydown", onKeyDown);
  host.addEventListener("focusout", flush);
  host.addEventListener("compositionstart", onCompositionStart);
  host.addEventListener("compositionend", onCompositionEnd);
  host.addEventListener("drop", onDrop);
  host.addEventListener("lvt:before-update", onBeforeUpdate);
  host.addEventListener("contextmenu", onContextMenu);
  host.addEventListener("pointerdown", onMenuPointerDown);
  document.addEventListener("pointerdown", onDocPointerDown);
  document.addEventListener("selectionchange", onSelectionChange);

  return {
    action,
    updateSend: (next) => (send = next),
    // Runs after every render: put the caret back in a row the render replaced.
    sync: () => {
      serverChangeNoted = false;
      settle(Number(host.getAttribute("data-ack") ?? 0));
      // prereview wrote an accepted suggestion into the file: undo does not take
      // that back (Revert on the card does), so the steps before it go.
      const w = host.getAttribute("data-writes") ?? "0";
      if (w !== writes) {
        writes = w;
        undoStack.length = 0;
        redoStack.length = 0;
      }
      // The comment box closed (Esc, or Save): the caret goes back to where the
      // reviewer was writing.
      // Only a comment started from here has a caret to give back.
      placeMenu();
      const box = returnTo ? host.querySelector<HTMLElement>(".edit-cards .composer") : null;
      const open = !!box;
      const closed = composerOpen && !open;
      if (box && !composerOpen) showComposer(box);
      composerOpen = open;
      if (closed && returnTo) {
        selectionToRestore = returnTo;
        returnTo = null;
        host.focus({ preventScroll: true });
      }
      const want = selectionToRestore;
      selectionToRestore = null;
      if (!want) return;
      // Untouched nodes keep the selection; resetting it then would only
      // dismiss the selection handles on a phone.
      // "Same point" is not enough: a render can leave the caret on the row,
      // outside the text element, where pos() reads it as column 0. The next
      // key would type there. Both ends must still sit inside a line's text.
      const now = savedSelection();
      const live = document.getSelection();
      if (!live) return;
      const inText = (n: Node | null | undefined) =>
        !!(n?.nodeType === Node.ELEMENT_NODE ? (n as Element) : n?.parentElement)?.closest(".content");
      if (
        now &&
        samePoint(now.anchor, want.anchor) &&
        samePoint(now.focus, want.focus) &&
        inText(live.anchorNode) &&
        inText(live.focusNode)
      ) {
        return;
      }
      const all = rows();
      const a = all.find((r) => idOf(r) === want.anchor.id);
      const f = all.find((r) => idOf(r) === want.focus.id);
      if (!a || !f) return;
      const [an, ao] = locate(a, want.anchor.col);
      const [fn, fo] = locate(f, want.focus.col);
      live.setBaseAndExtent(an, ao, fn, fo);
    },
    cleanup: () => {
      flush();
      host.removeEventListener("beforeinput", onBeforeInput as EventListener);
      host.removeEventListener("input", onInput);
      host.removeEventListener("keydown", onKeyDown);
      host.removeEventListener("focusout", flush);
      host.removeEventListener("compositionstart", onCompositionStart);
      host.removeEventListener("compositionend", onCompositionEnd);
      host.removeEventListener("drop", onDrop);
      host.removeEventListener("lvt:before-update", onBeforeUpdate);
      host.removeEventListener("contextmenu", onContextMenu);
      host.removeEventListener("pointerdown", onMenuPointerDown);
      document.removeEventListener("pointerdown", onDocPointerDown);
      document.removeEventListener("selectionchange", onSelectionChange);
      clearTimeout(selectionTimer);
      hideCommentButton();
      armed.delete(host);
    },
  };
}

/**
 * Arms every `lvt-fx:editor="<action>"` host under root. Idempotent: a host
 * that is already armed only gets the current send function and a caret sync.
 */
export function handleEditorDirectives(rootElement: Element, send: SendFn): void {
  for (const [element, entry] of Array.from(armed)) {
    if (!element.isConnected || !element.hasAttribute("lvt-fx:editor")) entry.cleanup();
  }
  for (const el of rootElement.querySelectorAll<HTMLElement>("[lvt-fx\\:editor]")) {
    const action = el.getAttribute("lvt-fx:editor");
    if (!action) {
      console.warn(`lvt-fx:editor requires an action name, got: ${JSON.stringify(action)}`);
      continue;
    }
    const existing = armed.get(el);
    if (existing && existing.action === action) {
      existing.updateSend(send);
      existing.sync();
      continue;
    }
    if (existing) existing.cleanup();
    armed.set(el, attachEditor(el, action, send));
  }
}

/** Sends pending edits and removes the listeners of every editor under root. */
export function teardownEditorForRoot(rootElement: Element): void {
  for (const [element, entry] of Array.from(armed)) {
    if (rootElement.contains(element)) entry.cleanup();
  }
}
