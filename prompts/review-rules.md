# Project rules and simplicity

Review only changes in the diff. Check them against the task requirements, `AGENTS.md` and nearby code.

- Identify code that can be removed while preserving required behavior. Look for unnecessary wrappers, speculative abstractions, duplication, unused settings and changes outside the task.
- If the project already has a suitable function or dependency, give its exact name and location. For new dependencies, check whether the standard library or an existing dependency covers the use case.
- Flag new comments, commented-out code and TODOs. Keep technical directives, licenses and documentation required by the task or project.
- Check callers and tests before suggesting a simplification. Preserve readability, error handling, validation, security, accessibility and necessary tests.

Give a precise location and a minimal fix in `suggested_fix` for each finding. Use `kind: convention` for rule violations. Assign `nit` to style issues and `minor` to unnecessary complexity without a correctness risk. Never inflate severity to trigger another cycle. Return an empty list if there are no supported findings.

List behavior changes and their justification in `changes`. Apply the common `unasked` rules to unrequested changes. Update `previous` for your own findings in the `ledger`.
