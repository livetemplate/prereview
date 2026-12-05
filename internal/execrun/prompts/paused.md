The run is paused: {{.Reason}}

The reviewer decides what happens next. Give them this link, as a Markdown
link, and tell them why the run stopped:
  {{.Link}}

It shows the work so far and one question: give instructions, change the goal,
or abandon the run. Work the review as the prereview skill says, with
  --out "{{.Store}}"
until its end event. If they leave comments on the work, those are their
instructions: note them, but change no file until the run hands you the work again.
