# Code quality

Review the code as you would a merge request from another developer.

1. List each behavior change and its justification in `changes`.
2. Check edge cases, error handling, limits, races, resource leaks, stale comments and test coverage for new behavior.
3. Inspect callers of the changed functions for regressions.
4. Compare the changes with project conventions in `AGENTS.md` and nearby files.
5. If a `ledger` is provided, update the status of your previous findings.
