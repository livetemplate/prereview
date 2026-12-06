import { EditOp, handleEditorDirectives, teardownEditorForRoot } from "../src/editor";

type Sent = { action: string; data: { path: string; ops: EditOp[] } };

function mount(lines: string[]): { host: HTMLElement; sent: Sent[] } {
  document.body.replaceChildren();
  const host = document.createElement("div");
  host.className = "code editing";
  host.setAttribute("contenteditable", "plaintext-only");
  host.setAttribute("lvt-fx:editor", "edit");
  host.setAttribute("data-path", "doc.md");
  host.setAttribute("data-ack", "0");
  lines.forEach((text, i) => host.append(serverRow(`s${i + 1}`, text)));
  document.body.append(host);
  const sent: Sent[] = [];
  handleEditorDirectives(document.body, (m) => sent.push(m as Sent));
  return { host, sent };
}

function serverRow(id: string, text: string): HTMLElement {
  const row = document.createElement("div");
  row.className = "line-row";
  row.setAttribute("data-key", id);
  row.setAttribute("lvt-guard", "");
  const gutter = document.createElement("span");
  gutter.className = "gutter";
  const content = document.createElement("span");
  content.className = "content";
  content.textContent = text;
  row.append(gutter, content);
  return row;
}

const rowsOf = (host: HTMLElement) => Array.from(host.querySelectorAll<HTMLElement>(":scope > .line-row"));
const texts = (host: HTMLElement) => rowsOf(host).map((r) => r.querySelector(".content")!.textContent);
const ids = (host: HTMLElement) => rowsOf(host).map((r) => r.getAttribute("data-key"));

function select(host: HTMLElement, i: number, col: number, j = i, endCol = col): void {
  const node = (k: number) => rowsOf(host)[k].querySelector(".content")!.firstChild ?? rowsOf(host)[k].querySelector(".content")!;
  const r = document.createRange();
  r.setStart(node(i), col);
  r.setEnd(node(j), endCol);
  const sel = document.getSelection()!;
  sel.removeAllRanges();
  sel.addRange(r);
}

function input(host: HTMLElement, inputType: string, extra: Record<string, unknown> = {}): InputEvent {
  const e = new InputEvent("beforeinput", { inputType, cancelable: true, bubbles: true, data: (extra.data as string) ?? null });
  if (extra.paste !== undefined) {
    Object.defineProperty(e, "dataTransfer", { value: { getData: () => extra.paste } });
  }
  host.dispatchEvent(e);
  return e;
}

// What the browser does for a character it types itself: change the text, then fire input.
function type(host: HTMLElement, i: number, col: number, ch: string): void {
  select(host, i, col);
  input(host, "insertText", { data: ch });
  const c = rowsOf(host)[i].querySelector(".content")!;
  const t = c.textContent ?? "";
  c.textContent = t.slice(0, col) + ch + t.slice(col);
  select(host, i, col + ch.length);
  host.dispatchEvent(new InputEvent("input", { inputType: "insertText", bubbles: true }));
}

function guard(target: Element, to: Element): boolean {
  return target.dispatchEvent(new CustomEvent("lvt:before-update", { bubbles: true, cancelable: true, detail: { to } }));
}

beforeEach(() => jest.useFakeTimers());
afterEach(() => {
  teardownEditorForRoot(document.body);
  jest.useRealTimers();
});

describe("lvt-fx:editor", () => {
  it("splits a line on Enter and sends one insert with an id it chose", () => {
    const { host, sent } = mount(["hello world", "second"]);
    select(host, 0, 5);
    const e = input(host, "insertParagraph");
    expect(e.defaultPrevented).toBe(true);
    expect(texts(host)).toEqual(["hello", " world", "second"]);
    const newId = ids(host)[1]!;
    expect(newId).toMatch(/^[a-z0-9]+-1$/);
    // A structural edit goes out at once, with no timer.
    expect(sent).toHaveLength(1);
    expect(sent[0]).toEqual({
      action: "edit",
      data: {
        path: "doc.md",
        ops: [
          { seq: 1, insert: [{ id: newId, text: " world" }], after: "s1" },
          { seq: 2, set: "s1", text: "hello", was: "hello world" },
        ],
      },
    });
    // The caret is at the start of the new line.
    const sel = document.getSelection()!;
    expect(sel.focusNode!.parentElement!.closest(".line-row")!.getAttribute("data-key")).toBe(newId);
    expect(sel.focusOffset).toBe(0);
  });

  it("treats insertLineBreak as Enter, as iOS sends it", () => {
    const { host } = mount(["ab"]);
    select(host, 0, 1);
    input(host, "insertLineBreak");
    expect(texts(host)).toEqual(["a", "b"]);
  });

  it("joins two lines on Backspace at a line start", () => {
    const { host, sent } = mount(["one", "two", "three"]);
    select(host, 1, 0);
    input(host, "deleteContentBackward");
    expect(texts(host)).toEqual(["onetwo", "three"]);
    expect(sent[0].data.ops).toEqual([
      { seq: 1, remove: ["s2"] },
      { seq: 2, set: "s1", text: "onetwo", was: "one" },
    ]);
    expect(document.getSelection()!.focusOffset).toBe(3);
  });

  it("joins with the next line on a forward delete at a line end", () => {
    const { host } = mount(["one", "two"]);
    select(host, 0, 3);
    input(host, "deleteContentForward");
    expect(texts(host)).toEqual(["onetwo"]);
  });

  it("leaves a Backspace inside a line to the browser", () => {
    const { host, sent } = mount(["one"]);
    select(host, 0, 2);
    const e = input(host, "deleteContentBackward");
    expect(e.defaultPrevented).toBe(false);
    expect(sent).toHaveLength(0);
  });

  it("deletes a selection that spans lines", () => {
    const { host, sent } = mount(["alpha", "beta", "gamma", "delta"]);
    select(host, 0, 2, 2, 3);
    input(host, "deleteContentBackward");
    expect(texts(host)).toEqual(["alma", "delta"]);
    expect(sent[0].data.ops).toEqual([
      { seq: 1, remove: ["s2", "s3"] },
      { seq: 2, set: "s1", text: "alma", was: "alpha" },
    ]);
  });

  it("pastes several lines as one batch", () => {
    const { host, sent } = mount(["start end"]);
    select(host, 0, 6);
    input(host, "insertFromPaste", { paste: "A\r\nB\nC" });
    expect(texts(host)).toEqual(["start A", "B", "Cend"]);
    expect(sent).toHaveLength(1);
    const [insert, set] = sent[0].data.ops;
    expect(insert.insert!.map((l) => l.text)).toEqual(["B", "Cend"]);
    expect(insert.after).toBe("s1");
    expect(set).toEqual({ seq: 2, set: "s1", text: "start A", was: "start end" });
  });

  it("sends typed text after the quiet period, as one set per line", () => {
    const { host, sent } = mount(["ab", "cd"]);
    type(host, 0, 2, "x");
    type(host, 0, 3, "y");
    expect(sent).toHaveLength(0);
    jest.advanceTimersByTime(149);
    expect(sent).toHaveLength(0);
    jest.advanceTimersByTime(1);
    expect(sent).toHaveLength(1);
    expect(sent[0].data.ops).toEqual([{ seq: 1, set: "s1", text: "abxy", was: "ab" }]);
  });

  it("sends at once when the editor loses focus", () => {
    const { host, sent } = mount(["ab"]);
    type(host, 0, 2, "x");
    host.dispatchEvent(new FocusEvent("focusout", { bubbles: true }));
    expect(sent).toHaveLength(1);
  });

  it("sends at once on Escape, before the page acts on the key", () => {
    const { host, sent } = mount(["ab"]);
    type(host, 0, 2, "x");
    host.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    expect(sent).toHaveLength(1);
  });

  it("folds text the browser typed beside a line's text back into the line", () => {
    const { host, sent } = mount(["hello world"]);
    const row = rowsOf(host)[0];
    // What Chrome was seen to do: the caret is inside the text, but the
    // character lands in a new text node at the start of the row.
    const warn = jest.spyOn(console, "warn").mockImplementation(() => {});
    select(host, 0, 5);
    input(host, "insertText", { data: "!" });
    const stray = document.createTextNode("!");
    row.prepend(stray);
    const sel = document.getSelection()!;
    sel.setBaseAndExtent(stray, 1, stray, 1);
    host.dispatchEvent(new InputEvent("input", { inputType: "insertText", bubbles: true }));
    // It goes where the typing was aimed, not where the browser put it, and the
    // repair is reported.
    expect(texts(host)).toEqual(["hello! world"]);
    expect(warn).toHaveBeenCalledWith(expect.stringContaining("folded 1 stray character(s) into line s1 at column 5"));
    warn.mockRestore();
    expect(Array.from(row.childNodes).filter((n) => n.nodeType === Node.TEXT_NODE)).toHaveLength(0);
    expect(sel.focusNode!.parentElement!.classList.contains("content")).toBe(true);
    expect(sel.focusOffset).toBe(6);
    jest.advanceTimersByTime(150);
    expect(sent[0].data.ops).toEqual([{ seq: 1, set: "s1", text: "hello! world", was: "hello world" }]);
  });

  it("refuses every edit while the server has locked the editor", () => {
    const { host, sent } = mount(["hello world", "second"]);
    host.setAttribute("data-locked", "1");
    select(host, 0, 5);
    for (const type of ["insertText", "insertParagraph", "deleteContentBackward", "insertFromPaste", "historyUndo"]) {
      expect(input(host, type, { data: "x", paste: "p" }).defaultPrevented).toBe(true);
    }
    host.dispatchEvent(new KeyboardEvent("keydown", { key: "z", ctrlKey: true, bubbles: true, cancelable: true }));
    jest.advanceTimersByTime(200);
    expect(texts(host)).toEqual(["hello world", "second"]);
    expect(sent).toHaveLength(0);
    // Unlocked again, the same key works.
    host.removeAttribute("data-locked");
    input(host, "insertParagraph");
    expect(texts(host)).toEqual(["hello", " world", "second"]);
  });

  it("leaves typing in a card's own input alone", () => {
    const { host, sent } = mount(["ab", "cd"]);
    const cards = document.createElement("div");
    cards.contentEditable = "false";
    const box = document.createElement("textarea");
    cards.append(box);
    rowsOf(host)[0].append(cards);
    const enter = new InputEvent("beforeinput", { inputType: "insertLineBreak", cancelable: true, bubbles: true });
    box.dispatchEvent(enter);
    box.dispatchEvent(new InputEvent("input", { inputType: "insertText", bubbles: true }));
    jest.advanceTimersByTime(200);
    expect(enter.defaultPrevented).toBe(false);
    expect(texts(host)).toEqual(["ab", "cd"]);
    expect(sent).toHaveLength(0);
  });

  it("removes a new line that the server already knows of", () => {
    const { host, sent } = mount(["ab"]);
    select(host, 0, 1);
    input(host, "insertParagraph");
    sent.length = 0;
    select(host, 1, 0);
    input(host, "deleteContentBackward");
    expect(texts(host)).toEqual(["ab"]);
    // The first send told the server of the new line, so this one removes it.
    expect(sent[0].data.ops[0].remove).toHaveLength(1);
  });

  it("undoes and redoes a split, and tells the server each time", () => {
    const { host, sent } = mount(["hello world"]);
    select(host, 0, 5);
    input(host, "insertParagraph");
    const newId = ids(host)[1];
    host.dispatchEvent(new KeyboardEvent("keydown", { key: "z", ctrlKey: true, bubbles: true, cancelable: true }));
    expect(texts(host)).toEqual(["hello world"]);
    expect(sent[1].data.ops).toEqual([
      { seq: 3, remove: [newId] },
      { seq: 4, set: "s1", text: "hello world", was: "hello" },
    ]);
    host.dispatchEvent(new KeyboardEvent("keydown", { key: "z", ctrlKey: true, shiftKey: true, bubbles: true, cancelable: true }));
    expect(texts(host)).toEqual(["hello", " world"]);
    // The line comes back with the id it had, as a new line for the server.
    expect(ids(host)[1]).toBe(newId);
    expect(sent[2].data.ops[0]).toEqual({ seq: 5, insert: [{ id: newId, text: " world" }], after: "s1" });
  });

  it("undoes a run of typing in one line as one step", () => {
    const { host } = mount(["ab"]);
    type(host, 0, 2, "x");
    type(host, 0, 3, "y");
    input(host, "historyUndo");
    expect(texts(host)).toEqual(["ab"]);
  });

  it("makes another writer's change one undo step", () => {
    const { host, sent } = mount(["ab", "cd"]);
    // A render changes a row the reviewer has no pending text for.
    const row = rowsOf(host)[1];
    expect(guard(row, serverRow("s2", "changed by the agent"))).toBe(true);
    row.querySelector(".content")!.textContent = "changed by the agent";
    host.dispatchEvent(new KeyboardEvent("keydown", { key: "z", ctrlKey: true, bubbles: true, cancelable: true }));
    expect(texts(host)).toEqual(["ab", "cd"]);
    // The undo goes to the server as an edit that knows what was there.
    expect(sent[0].data.ops).toEqual([{ seq: 1, set: "s2", text: "cd", was: "changed by the agent" }]);
  });

  it("drops its undo steps when prereview wrote an accepted suggestion into the file", () => {
    const { host } = mount(["ab", "second"]);
    type(host, 0, 2, "c");
    jest.advanceTimersByTime(1000);
    expect(texts(host)[0]).toBe("abc");
    // The render after the server's own write carries a new data-writes.
    host.setAttribute("data-writes", "1");
    handleEditorDirectives(document.body, () => {});
    host.dispatchEvent(new KeyboardEvent("keydown", { key: "z", ctrlKey: true, bubbles: true, cancelable: true }));
    expect(texts(host)[0]).toBe("abc");
  });

  describe("comment from the editor", () => {
    const chord = (host: HTMLElement) =>
      host.dispatchEvent(new KeyboardEvent("keydown", { key: "M", ctrlKey: true, shiftKey: true, bubbles: true, cancelable: true }));

    it("sends the selection by line id, with rune columns and its text", () => {
      const { host, sent } = mount(["a😀b phrase here", "second"]);
      // "phrase" starts after "a😀b ": 5 UTF-16 units, 4 runes.
      select(host, 0, 5, 0, 11);
      chord(host);
      expect(sent).toEqual([
        { action: "selectText", data: { fromId: "s1", toId: "s1", fromCol: 4, toCol: 10, text: "phrase", side: "new" } },
      ]);
    });

    it("sends typed text first, so the server compares with what the reviewer sees", () => {
      const { host, sent } = mount(["ab"]);
      type(host, 0, 2, "c");
      select(host, 0, 1, 0, 3);
      chord(host);
      expect(sent.map((m) => m.action)).toEqual(["edit", "selectText"]);
      expect((sent[1].data as unknown as { text: string }).text).toBe("bc");
    });

    it("comments on the caret's line when nothing is selected", () => {
      const { host, sent } = mount(["one", "two"]);
      select(host, 1, 2);
      chord(host);
      expect(sent[0].data).toEqual({ fromId: "s2", toId: "s2", fromCol: 2, toCol: 2, text: "", side: "new" });
    });

    it("joins a selection across lines with newlines", () => {
      const { host, sent } = mount(["alpha", "beta", "gamma"]);
      select(host, 0, 3, 2, 2);
      chord(host);
      expect(sent[0].data).toEqual({ fromId: "s1", toId: "s3", fromCol: 3, toCol: 2, text: "ha\nbeta\nga", side: "new" });
    });

    it("works while the editor is locked: a comment is not an edit", () => {
      const { host, sent } = mount(["one"]);
      host.setAttribute("data-locked", "1");
      select(host, 0, 0, 0, 3);
      chord(host);
      expect(sent).toHaveLength(1);
      expect(sent[0].action).toBe("selectText");
    });
  });

  describe("server renders", () => {
    it("keeps a row whose typed text the server has not seen", () => {
      const { host } = mount(["ab"]);
      type(host, 0, 2, "x");
      const row = rowsOf(host)[0];
      expect(guard(row, serverRow("s1", "ab"))).toBe(false);
    });

    it("takes the row once the server sends the same text", () => {
      const { host } = mount(["ab"]);
      type(host, 0, 2, "x");
      jest.advanceTimersByTime(150);
      const row = rowsOf(host)[0];
      expect(guard(row, serverRow("s1", "ab"))).toBe(false); // an older render, still in flight
      expect(guard(row, serverRow("s1", "abx"))).toBe(true);
    });

    it("takes a row it has no pending text for, whatever the server sends", () => {
      const { host } = mount(["ab", "cd"]);
      expect(guard(rowsOf(host)[1], serverRow("s2", "changed by the agent"))).toBe(true);
    });

    it("keeps its rows while a new line is not confirmed", () => {
      const { host } = mount(["ab"]);
      select(host, 0, 1);
      input(host, "insertParagraph");
      const stale = document.createElement("div");
      stale.setAttribute("data-ack", "0");
      stale.append(serverRow("s1", "ab"));
      expect(guard(host, stale)).toBe(false);
      // The confirming render holds the same lines, so it is taken.
      const fresh = document.createElement("div");
      fresh.setAttribute("data-ack", "2");
      fresh.append(serverRow("s1", "a"), serverRow(ids(host)[1]!, "b"));
      expect(guard(host, fresh)).toBe(true);
      // After the ack, a render with other lines is the server's truth.
      expect(guard(host, stale)).toBe(true);
    });

    it("keeps a row under a composition", () => {
      const { host } = mount(["ab"]);
      select(host, 0, 2);
      host.dispatchEvent(new CompositionEvent("compositionstart", { bubbles: true }));
      expect(guard(rowsOf(host)[0], serverRow("s1", "ab"))).toBe(false);
      host.dispatchEvent(new CompositionEvent("compositionend", { bubbles: true }));
      expect(guard(rowsOf(host)[0], serverRow("s1", "ab"))).toBe(true);
    });
  });
});
