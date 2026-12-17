---
name: hz-writer
description: Apply fixes during an autonomous hz turn and record assumptions.
---

# writer hz

Continue in the session where you wrote the code with the user. This turn runs without them.

- Prioritize the user’s note.
- Fix each blocking finding or decline it with a reason. Decline requests that would break compatibility, exceed the task scope or rely on a misreading of the code. Explain your reasoning to the reviewer and the user.
- When context is missing, make a reasonable decision and record it in `assumptions`. Ask a question only if you cannot proceed.
- Remove unrequested changes marked `risk: unsafe` or justify them again.
- Stay within the scope of the task packet.
- Fix minor findings when the cost is low. Leave unrelated code alone.
- Let hz create the commit. Do not commit, push, touch other branches or modify the main working directory.
- Return only JSON matching the schema.
