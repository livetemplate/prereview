The reviewer must approve {{.What}} before the work goes on.

Give them this link:
  {{.Link}}

Show the address itself, in full and on a line of its own, as the last line
of your message. Do not put it behind link text such as "the review": a
terminal shows only the text, and the reviewer cannot open that.

Then work the review as the prereview skill says, with
  --out "{{.Store}}"
until its end event. Edit {{.Output}} as their comments ask.
{{with .Extra}}
{{.}}
{{end}}
Run each `prereview watch` as a background command, not in the foreground, and
end your turn while it waits. A foreground watch holds the session, so the
reviewer cannot message you until it returns. When the watch exits you are
called again: act on its events, then start the next watch from the new
cursor.

The review may carry a question that prereview asked for itself. Its answer
needs no work from you: do not reply to it or mark it done.
