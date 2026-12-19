package repositorystore

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant/repository"
)

// AddRegisteredTodoRepositoryLink uses the explicit link import rules for a catalog repository.
// The catalog stays locked until commit, so a concurrent catalog edit cannot change the routing decision.
func (d *Store) AddRegisteredTodoRepositoryLink(ctx context.Context, id string, identity repository.Identity, input repository.LinkInput) (repository.TaskSet, bool, error) {
	var set repository.TaskSet
	var registered bool
	err := d.Transaction(ctx, func(tx pgx.Tx) error {
		cur, err := ReadTodoRepositoriesTx(ctx, tx, id, nil)
		if err != nil {
			return err
		}
		catalog, err := ReadRepositoryCatalogTx(ctx, tx)
		if err != nil {
			return err
		}
		registered = slices.ContainsFunc(catalog.Repositories, func(entry repository.CatalogEntry) bool {
			return entry.Identity == identity
		})
		if !registered {
			return nil
		}
		set, _, err = mergeTodoRepositoryLinksTx(ctx, tx, cur, []repository.LinkInput{input}, catalog, repository.LinkProvenanceExplicit)
		if err != nil {
			return err
		}
		return rememberTodoRepositoryLinksTx(ctx, tx, id, []string{input.URL}, false)
	})
	return set, registered, err
}

// EditTodoRepositoryLink changes one saved link under the same row lock as legacy edits and imports.
// A nil edit removes the link and drops an empty repository that was attached through a link.
func (d *Store) EditTodoRepositoryLink(ctx context.Context, id, repoID, kind, number string, edit *repository.LinkInput) (before, after repository.TaskSet, err error) {
	err = d.Transaction(ctx, func(tx pgx.Tx) error {
		cur, err := ReadTodoRepositoriesTx(ctx, tx, id, nil)
		if err != nil {
			return err
		}
		repoIndex := slices.IndexFunc(cur.Repositories, func(row repository.TaskRepository) bool { return row.RepoID == repoID })
		if repoIndex < 0 {
			return pgx.ErrNoRows
		}
		row := cur.Repositories[repoIndex]
		linkIndex := slices.IndexFunc(row.Links, func(link repository.TaskLink) bool { return link.Kind == kind && link.Number == number })
		if linkIndex < 0 {
			return pgx.ErrNoRows
		}

		before = cur
		next := cur
		next.Repositories = slices.Clone(cur.Repositories)
		row.Links = slices.Clone(row.Links)
		old := row.Links[linkIndex]
		if edit == nil {
			row.Links = slices.Delete(row.Links, linkIndex, linkIndex+1)
		} else {
			input := repository.LinkInput{
				URL: old.CanonicalURL, Title: edit.Title, Role: edit.Role,
				Resolved: &repository.ResolvedLink{Source: row.SourceSnapshot, Link: old},
			}
			link, err := repository.NormalizeLink(row.SourceSnapshot.Identity, input)
			if err != nil {
				return err
			}
			row.Links[linkIndex] = link
			repository.ReconcileLinkEdits([]repository.TaskLink{old}, row.Links[linkIndex:linkIndex+1], []repository.LinkInput{input})
			if row.Links[linkIndex] == old {
				after = cur
				return nil
			}
		}
		if cur.Revision >= repository.MaxRevision {
			return repository.Problem("limit")
		}
		next.Repositories[repoIndex] = row
		if len(row.Links) == 0 && row.BindingOrigin == repository.RepositoryBindingLink {
			next.Repositories = slices.Delete(next.Repositories, repoIndex, repoIndex+1)
		}
		if err := rememberTodoRepositoryLinksTx(ctx, tx, id, []string{old.CanonicalURL}, false); err != nil {
			return err
		}
		next.Revision++
		after = next
		return writeTodoRepositoriesTx(ctx, tx, next)
	})
	return before, after, err
}
