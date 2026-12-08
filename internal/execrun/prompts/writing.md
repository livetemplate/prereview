Write it in plain English, so a reader outside this code understands it on one
read. These rules apply to the prose, never to code, commands, flags, file
paths, names or quoted errors:

- One fact or one instruction per sentence. At most 20 words for an
  instruction and 25 for an explanation.
- Active voice and simple tenses. Name who or what acts: "the client keeps the
  lock", not "the lock is kept".
- Put the condition before the command: "If the build fails, read the log."
- Use "can", "will" and "must". Do not use "should", "would", "may", "might"
  or "could".
- One word for one thing, through the whole file. Do not change the word to
  vary the text.
- Say what a term means the first time you use it, in under ten words.
- State the fact, not its importance. Leave out words that carry no fact:
  robust, seamless, comprehensive, leverage, crucial, "in order to".
- No semicolons and no dashes between clauses. Write two sentences, or name
  the relation: because, but, for example.
- No bold for emphasis and no label in bold at the start of a line. Use a list
  only for three or more parallel items or for steps in order.

{{with .Skills}}Load these skills before you write, and follow them: {{.}}. They are the
reviewer's preferences, learned from their reviews.

{{end}}If you have a skill named simple-english, load it and follow it. If the
reviewer's own writing skills are loaded, they come first where they differ.
