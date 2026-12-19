# Repository bindings and issue or PR links

Use the owner's URL or full path to identify a repository. Search `repositories_list` when ambiguous. Saving it to the Assistant's catalog with `repository_add` requires owner approval, which the `autonomous` orchestration tier grants cardless with an audit entry. Resolve the checkout path separately.

For a requested offline save, use `save_mode: "reference"` with an HTTPS or Git SSH repository root. Use `agent_check_url` only for a credential-free link to your check. Report the returned `repo_id` and verification status.

Read current bindings with `todo_repositories_get(id)` and catalog IDs/revision with `repositories_list`. Preserve associations outside the requested change, and reread on a revision conflict. A link association alone cannot complete a task.

- `todo_repositories_set(id, expected_revision, expected_catalog_revision, repositories)` — full replacement, `[]` clears all. Each entry needs `repo_id` and may include `directory_alias`, `requested_ref` and `links`. A ref takes `kind` and `value` except for `default`, which takes no `value`.
- `todo_repository_links_add(id, urls?, links?, role?)` — provide 1–50 URLs across the two lists. Each `links` entry takes `url` with optional `title` and `role`. An entry's role overrides the batch role.
- `todo_repository_links_set(id, repo_id, expected_revision, links)` — replace the source's links, with `[]` to clear. In both set tools and `todo_create` bindings, each link identifies either `url` or `kind` + `number` (string), never both.

Use `role: "delivery"` only for the to-do's own output and `role: "reference"` for related material. Report the saved associations.
