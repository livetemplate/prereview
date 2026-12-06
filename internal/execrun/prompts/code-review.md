The checks pass. The reviewer now reviews the work.

Give them this link, as a Markdown link:
  {{.Link}}

Then work the review as the prereview skill says, with
  --out "{{.Store}}"
until its end event. Make the changes their comments ask for in {{.Dir}},
mark each comment done, and keep the goal in {{.GoalPath}} true: do not break
a "Must stay true" line to satisfy a comment. Say so in a reply instead.
Do not commit or push.

The review asks them one question: what may be done with the work once they
approve. Nothing is committed or pushed unless they choose it there, so point
them to it before they approve.

Their approval counts only for what their page shows. After your last edit,
tell them to refresh before they approve.
