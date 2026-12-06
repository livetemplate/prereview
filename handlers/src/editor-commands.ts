// The editor's keys and toolbar buttons as text changes (#304 M2).
//
// Each command is a pure function: it reads the lines and the selection, and
// returns one replacement of a range plus the selection to show after it. The
// editor makes the replacement with the same code as typing, so a command
// reaches the server as ordinary edit ops.

export interface Pos {
  i: number; // line index, 0-based
  col: number; // UTF-16 offset in the line
}

// A selection in document order: a is never after b.
export interface Sel {
  a: Pos;
  b: Pos;
}

export interface Change {
  from: Pos;
  to: Pos;
  text: string;
  sel: Sel;
}

export interface Options {
  indent: string; // one indent step of this file: "\t" or spaces
  markdown: boolean;
}

export type Command = (lines: string[], sel: Sel, opts: Options) => Change | null;

const collapsed = (s: Sel) => s.a.i === s.b.i && s.a.col === s.b.col;

// indentUnit is the indent step a file already uses: a tab when any line starts
// with one, else the smallest run of leading spaces. A file with no indented
// line gets fallback.
export function indentUnit(lines: string[], fallback: string): string {
  let spaces = 0;
  for (const line of lines) {
    if (line.startsWith("\t")) return "\t";
    const n = line.length - line.trimStart().length;
    if (n > 0 && line.trim() !== "" && line[0] === " " && (spaces === 0 || n < spaces)) spaces = n;
  }
  return spaces > 0 ? " ".repeat(spaces) : fallback;
}

// lastLine is the last line a selection touches. A selection that ends at the
// start of a line does not touch that line.
function lastLine(sel: Sel): number {
  return sel.b.i > sel.a.i && sel.b.col === 0 ? sel.b.i - 1 : sel.b.i;
}

// rewriteLines replaces every line the selection touches with fn(line). The
// selection keeps its place in the text: each end moves with its own line.
function rewriteLines(lines: string[], sel: Sel, fn: (line: string, k: number) => string): Change | null {
  const first = sel.a.i;
  const last = lastLine(sel);
  const next = lines.slice(first, last + 1).map(fn);
  if (next.every((t, k) => t === lines[first + k])) return null;
  const shift = (p: Pos): Pos => {
    if (p.i < first || p.i > last) return p;
    const grew = next[p.i - first].length - lines[p.i].length;
    if (p.col === 0 && grew > 0) return p; // a marker goes in after a line-start point
    return { i: p.i, col: Math.max(0, Math.min(next[p.i - first].length, p.col + grew)) };
  };
  return {
    from: { i: first, col: 0 },
    to: { i: last, col: lines[last].length },
    text: next.join("\n"),
    sel: { a: shift(sel.a), b: shift(sel.b) },
  };
}

export const indent: Command = (lines, sel, opts) =>
  rewriteLines(lines, sel, (line) => (line === "" ? line : opts.indent + line));

export const outdent: Command = (lines, sel, opts) =>
  rewriteLines(lines, sel, (line) => {
    if (line.startsWith(opts.indent)) return line.slice(opts.indent.length);
    if (line.startsWith("\t")) return line.slice(1);
    return line.replace(/^ {1,8}/, (m) => m.slice(Math.min(m.length, opts.indent.length)));
  });

// tab indents the selected lines, or inserts one indent step at the caret.
export const tab: Command = (lines, sel, opts) => {
  if (!collapsed(sel)) return indent(lines, sel, opts);
  const at = { i: sel.a.i, col: sel.a.col + opts.indent.length };
  return { from: sel.a, to: sel.a, text: opts.indent, sel: { a: at, b: at } };
};

// A list, task or quote marker at the start of a line.
const marker = /^(\s*)(?:([-*+]) (\[[ xX]\] )?|(\d+)([.)]) |(>) ?)/;

// enter breaks the line. The new line keeps the indent of the old one, and in
// Markdown it continues a list or a quote. Enter on an empty list item ends
// the list: the marker goes.
export const enter: Command = (lines, sel, opts) => {
  const line = lines[sel.a.i];
  const lead = line.slice(0, line.length - line.trimStart().length);
  let prefix = lead.slice(0, Math.min(lead.length, sel.a.col));
  const m = opts.markdown ? marker.exec(line) : null;
  if (m && sel.a.col >= m[0].length) {
    if (collapsed(sel) && line.slice(m[0].length).trim() === "") {
      const at = { i: sel.a.i, col: 0 };
      return { from: at, to: { i: sel.a.i, col: line.length }, text: "", sel: { a: at, b: at } };
    }
    if (m[2]) prefix = `${m[1]}${m[2]} ${m[3] ? "[ ] " : ""}`;
    else if (m[4]) prefix = `${m[1]}${Number(m[4]) + 1}${m[5]} `;
    else prefix = `${m[1]}> `;
  }
  const at = { i: sel.a.i + 1, col: prefix.length };
  return { from: sel.a, to: sel.b, text: "\n" + prefix, sel: { a: at, b: at } };
};

// move shifts the selected lines one line up (by -1) or down (by 1).
export function move(by: -1 | 1): Command {
  return (lines, sel) => {
    const first = sel.a.i;
    const last = lastLine(sel);
    const lo = by < 0 ? first - 1 : first;
    const hi = by < 0 ? last : last + 1;
    if (lo < 0 || hi >= lines.length) return null;
    const block = lines.slice(first, last + 1);
    const next = by < 0 ? [...block, lines[lo]] : [lines[hi], ...block];
    return {
      from: { i: lo, col: 0 },
      to: { i: hi, col: lines[hi].length },
      text: next.join("\n"),
      sel: { a: { i: sel.a.i + by, col: sel.a.col }, b: { i: sel.b.i + by, col: sel.b.col } },
    };
  };
}

// wrap puts open before the selection and close after it, and keeps the same
// text selected. A selection that is already wrapped is unwrapped. With no
// selection the pair goes in at the caret, with the caret between.
export function wrap(open: string, close = open, toggle = true): Command {
  return (lines, sel) => {
    const before = lines[sel.a.i].slice(0, sel.a.col);
    const after = lines[sel.b.i].slice(sel.b.col);
    if (toggle && before.endsWith(open) && after.startsWith(close)) {
      const a = { i: sel.a.i, col: sel.a.col - open.length };
      const b = { i: sel.b.i, col: sel.b.col - (sel.b.i === sel.a.i ? open.length : 0) };
      return {
        from: a,
        to: { i: sel.b.i, col: sel.b.col + close.length },
        text: selected(lines, sel),
        sel: { a, b },
      };
    }
    const a = { i: sel.a.i, col: sel.a.col + open.length };
    const b = { i: sel.b.i, col: sel.b.col + (sel.b.i === sel.a.i ? open.length : 0) };
    return { from: sel.a, to: sel.b, text: open + selected(lines, sel) + close, sel: { a, b } };
  };
}

// selected is the text of a selection, lines joined with "\n".
export function selected(lines: string[], sel: Sel): string {
  if (sel.a.i === sel.b.i) return lines[sel.a.i].slice(sel.a.col, sel.b.col);
  return [lines[sel.a.i].slice(sel.a.col), ...lines.slice(sel.a.i + 1, sel.b.i), lines[sel.b.i].slice(0, sel.b.col)].join("\n");
}

// link turns the selection into [selection](url). Given no url it writes the
// word "url" there and selects it, ready to type over. With no selection the
// caret goes between the square brackets.
export function link(url = ""): Command {
  return (lines, sel) => {
    const text = selected(lines, sel);
    if (text.includes("\n")) return null;
    const target = url || "url";
    const start = sel.a.col + 1 + text.length + 2;
    let a: Pos = { i: sel.a.i, col: start };
    let b: Pos = { i: sel.a.i, col: start + target.length };
    if (url) a = b = { i: sel.a.i, col: start + target.length + 1 };
    else if (text === "") a = b = { i: sel.a.i, col: sel.a.col + 1 };
    return { from: sel.a, to: sel.b, text: `[${text}](${target})`, sel: { a, b } };
  };
}

// The marker a line may already carry: a list, task, quote or heading one.
const anyMarker = /^(?:[-*+] (?:\[[ xX]\] )?|\d+[.)] |> ?|#{1,6} )/;

// block toggles a block marker on every selected line, after its indent. When
// all lines carry it, it comes off. Otherwise each line gets it, in place of
// the marker the line had. has matches the marker at the start of a line's
// text; want gives the marker for the k-th selected line.
function block(want: (k: number) => string, has: RegExp): Command {
  return (lines, sel) => {
    const split = (line: string) => {
      const lead = line.slice(0, line.length - line.trimStart().length);
      return [lead, line.slice(lead.length)];
    };
    const all = lines.slice(sel.a.i, lastLine(sel) + 1).every((l) => has.test(split(l)[1]));
    return rewriteLines(lines, sel, (line, k) => {
      const [lead, text] = split(line);
      return lead + (all ? text.replace(has, "") : want(k) + text.replace(anyMarker, ""));
    });
  };
}

export const commands: Record<string, Command> = {
  bold: wrap("**"),
  italic: wrap("_"),
  code: wrap("`"),
  link: link(),
  heading: (lines, sel) => {
    // One button steps a line through ## and ###, then back to plain text.
    const line = lines[sel.a.i];
    const level = /^(#{1,6}) /.exec(line)?.[1].length ?? 0;
    const next = level === 0 ? "## " : level === 2 ? "### " : "";
    return rewriteLines(lines, { a: sel.a, b: sel.a }, (l) => next + l.replace(/^#{1,6} /, ""));
  },
  list: block(() => "- ", /^[-*+] (?!\[[ xX]\] )/),
  numbered: block((k) => `${k + 1}. `, /^\d+[.)] /),
  task: block(() => "- [ ] ", /^[-*+] \[[ xX]\] /),
  quote: block(() => "> ", /^> ?/),
};

// pairs are the characters that wrap a selection when typed over it.
export const pairs: Record<string, string> = { "(": ")", "[": "]", '"': '"', "`": "`" };
