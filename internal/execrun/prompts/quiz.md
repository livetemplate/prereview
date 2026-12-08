Before you work the review, write a quiz for the reviewer about this change,
so they understand what they are about to push. Write 3 to 5 questions on the
decisions in it: one or two about the design as a whole, the rest about the
choices inside it. Take them from the change on the review's page and from the
decisions file {{.Decisions}}. Do not ask about wording or names.

Anchor each question on the lines of the page it is about: file "{{.Page}}",
kind "line", side "new". Use the probe "rationale", "consequence" or
"decision". Give each an explanation the reviewer sees after they answer.
Load the reviewer's quiz skill (write_with.quiz) before you write. Save the
quiz as JSON and submit it:
  {{.Cmd}} quiz --out "{{.Store}}" --file <the JSON file>
Fix what it reports, and submit again with the same id.
