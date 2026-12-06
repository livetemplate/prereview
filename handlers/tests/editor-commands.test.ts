import { Change, Command, Sel, commands, enter, indentUnit, link, move, outdent, tab, wrap } from "../src/editor-commands";

// apply runs a command on text where "|" marks the caret, or "[" and "]" the
// two ends of a selection, and returns the text after it marked the same way.
function apply(cmd: Command, marked: string, opts = { indent: "  ", markdown: true }): string {
  const lines = marked.split("\n");
  const sel: Partial<Sel> = {};
  lines.forEach((line, i) => {
    for (;;) {
      const col = line.search(/[|«»]/);
      if (col < 0) break;
      const ch = line[col];
      line = line.slice(0, col) + line.slice(col + 1);
      if (ch !== "»") sel.a = { i, col };
      if (ch !== "«") sel.b = { i, col };
    }
    lines[i] = line;
  });
  const ch = cmd(lines, sel as Sel, opts);
  if (!ch) return "(nothing)";
  return show(lines, ch);
}

function show(lines: string[], ch: Change): string {
  const head = lines.slice(0, ch.from.i).concat(lines[ch.from.i].slice(0, ch.from.col)).join("\n");
  const tail = [lines[ch.to.i].slice(ch.to.col)].concat(lines.slice(ch.to.i + 1)).join("\n");
  const out = (head + ch.text + tail).split("\n");
  const same = ch.sel.a.i === ch.sel.b.i && ch.sel.a.col === ch.sel.b.col;
  const put = (p: { i: number; col: number }, mark: string) => (out[p.i] = out[p.i].slice(0, p.col) + mark + out[p.i].slice(p.col));
  if (same) put(ch.sel.a, "|");
  else {
    put(ch.sel.b, "»");
    put(ch.sel.a, "«");
  }
  return out.join("\n");
}

describe("editor commands", () => {
  it("wraps the selection and keeps it selected; a second run unwraps", () => {
    expect(apply(commands.bold, "a «word» here")).toBe("a **«word»** here");
    expect(apply(commands.bold, "a **«word»** here")).toBe("a «word» here");
    expect(apply(commands.italic, "say |")).toBe("say _|_");
    expect(apply(commands.code, "«a\nb»")).toBe("`«a\nb»`");
  });

  it("wraps with a typed pair without toggling", () => {
    expect(apply(wrap("(", ")", false), "f(«x»)")).toBe("f((«x»))");
  });

  it("makes a link: the url is selected to type over, or pasted in", () => {
    expect(apply(link(), "see «the docs» now")).toBe("see [the docs](«url») now");
    expect(apply(link("https://x.y"), "see «the docs» now")).toBe("see [the docs](https://x.y)| now");
    expect(apply(link(), "see |")).toBe("see [|](url)");
    expect(apply(link(), "«a\nb»")).toBe("(nothing)");
  });

  it("toggles block markers on every selected line", () => {
    expect(apply(commands.list, "«one\ntwo»")).toBe("«- one\n- two»");
    expect(apply(commands.list, "«- one\n- two»")).toBe("«one\ntwo»");
    expect(apply(commands.numbered, "«- one\n  - two»")).toBe("«1. one\n  2. two»");
    expect(apply(commands.task, "- do| it")).toBe("- [ ] do| it");
    expect(apply(commands.task, "- [x] do| it")).toBe("do| it");
    expect(apply(commands.quote, "said|")).toBe("> said|");
    // A selection that ends at the start of a line leaves that line alone.
    expect(apply(commands.list, "«one\n»two")).toBe("«- one\n»two");
  });

  it("steps a heading through ##, ### and plain text", () => {
    expect(apply(commands.heading, "Title|")).toBe("## Title|");
    expect(apply(commands.heading, "## Title|")).toBe("### Title|");
    expect(apply(commands.heading, "### Title|")).toBe("Title|");
  });

  it("indents with the file's unit, and outdents", () => {
    const tabs = { indent: "\t", markdown: false };
    expect(apply(tab, "x|", tabs)).toBe("x\t|");
    expect(apply(tab, "«a\n\nb»", tabs)).toBe("«\ta\n\n\tb»");
    expect(apply(tab, "- a|")).toBe("- a  |");
    expect(apply(outdent, "    a|")).toBe("  a|");
    expect(apply(outdent, "\ta|", tabs)).toBe("a|");
    expect(apply(outdent, "a|")).toBe("(nothing)");
  });

  it("finds the indent unit of a file", () => {
    expect(indentUnit(["func f() {", "\treturn", "}"], "  ")).toBe("\t");
    expect(indentUnit(["a:", "    b:", "        c: 1"], "  ")).toBe("    ");
    expect(indentUnit(["a", "b"], "\t")).toBe("\t");
  });

  it("keeps the indent on Enter, and continues a Markdown list", () => {
    const code = { indent: "\t", markdown: false };
    expect(apply(enter, "\tif x {|", code)).toBe("\tif x {\n\t|");
    expect(apply(enter, "- one|")).toBe("- one\n- |");
    expect(apply(enter, "  3. three|")).toBe("  3. three\n  4. |");
    expect(apply(enter, "- [x] done|")).toBe("- [x] done\n- [ ] |");
    expect(apply(enter, "> quote|")).toBe("> quote\n> |");
    // Enter on an empty item ends the list.
    expect(apply(enter, "- one\n- |")).toBe("- one\n|");
    // In a code file a dash is only text.
    expect(apply(enter, "- one|", code)).toBe("- one\n|");
    // Before the marker, Enter is a plain break.
    expect(apply(enter, "|- one")).toBe("\n|- one");
  });

  it("moves the selected lines up and down", () => {
    expect(apply(move(-1), "a\nb|\nc")).toBe("b|\na\nc");
    expect(apply(move(1), "«a\nb»\nc")).toBe("c\n«a\nb»");
    expect(apply(move(-1), "a|\nb")).toBe("(nothing)");
    expect(apply(move(1), "a\nb|")).toBe("(nothing)");
  });
});
