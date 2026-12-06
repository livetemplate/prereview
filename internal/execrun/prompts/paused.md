The run is paused: {{.Reason}}

Stop work now. Change no file while the run is paused, and stop any work you
started in the background: the reviewer has not yet said what happens to it.

The reviewer decides what happens next. Before anything else, tell them why
the run stopped and give them this link:
  {{.Link}}

Show the address itself, in full and on a line of its own, as the last line
of your message. Do not put it behind link text such as "the review": a
terminal shows only the text, and the reviewer cannot open that.

It shows the work so far and one question: what should happen to the run. Watch the review as the prereview skill says, with
  --out "{{.Store}}"
Their answer to that question is their decision. As soon as a snapshot holds
it, run the command below. Do not wait for the review's end event, and do not
reply to the question or mark it done. If they leave comments on the work,
those are their instructions: note them. The run hands you the work again
when they answer.
