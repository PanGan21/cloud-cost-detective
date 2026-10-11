# Agent guidelines

## Principles

- Correctness first, then simplicity. Do not trade either for cleverness or speed.
- Pick the simplest solution that fully solves the problem. No speculative abstractions, options, or layers "for later".
- Read the surrounding code before you change it. Match its style, naming, and idioms.
- If a requirement is unclear, ask. Do not guess on decisions that are hard to undo.

## Code

- Small functions with one job and clear names. Prefer plain data and plain functions over class hierarchies.
- Handle errors explicitly. Never swallow them. Fail with a message that says what went wrong and how to fix it.
- No dead code, no commented-out code, no unused dependencies.
- Add a dependency only when it removes real complexity.
- Tests cover behavior and edge cases, not implementation details. Run them before you commit.

## Comments

- Code explains itself through names and structure. Comment only when the reason is not obvious from the code: a constraint, a workaround, a non-obvious decision.
- Keep comments short. One line is usually enough. No banner comments, no restating what the code does, no change logs in comments.

## UX

- The interface must be very simple. One primary action for each screen. Plain words, sentence case, no jargon.
- Good defaults so that the user changes nothing to get a useful result.
- Error messages say what happened and how to fix it. Empty states tell the user what to do next.

## Changes

- Make surgical changes. Touch only what the task needs. No drive-by refactors, renames, or formatting changes in unrelated code.
- If you find an unrelated problem, mention it. Do not fix it in the same change.
- Before you delete or overwrite something, look at it first.

## Commits

- Split work into small commits. Each commit has one purpose and leaves the project in a working state (builds and passes tests).
- Use [Conventional Commits](https://www.conventionalcommits.org/):

  ```text
  <type>(<optional scope>): <summary>

  <optional body: why the change was made, not what the diff shows>
  ```

  - Types: `feat`, `fix`, `refactor`, `perf`, `test`, `docs`, `build`, `ci`, `chore`, `style`, `revert`.
  - Summary: imperative mood, lowercase, no period, 72 characters or fewer.
  - Breaking change: add `!` after the type or scope, and a `BREAKING CHANGE:` footer.
- Commit with the git identity that is already configured. Do not change `user.name` or `user.email`, and do not set a different author.
- Do not add any AI attribution: no `Co-Authored-By` trailers for AI tools, no "Generated with" lines, and no mention of an AI assistant in commit messages, pull requests, code, or comments.
- Commit or push only when asked.

## This project

- Read [docs/architecture.md](docs/architecture.md) before you make changes. It is the source of truth for components, data model, and UI.
- Documentation follows ASD-STE100 Simplified Technical English structural rules: short sentences, active voice, no semicolons, no phrasal verbs, one meaning for each term.
