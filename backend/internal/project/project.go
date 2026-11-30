// Package project stores projects: a key, a name and description, the
// repository, the ticket project and the departments a project's documents are filed
// under. Every read and write runs in the caller's transaction (db.WithUser); the
// policies of migration 0058 decide who may change what.
package project

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/db"
)

// ErrNotFound means there is no project with that key.
var ErrNotFound = errors.New("no project with this key — set_project registers one")

// ErrInvalid wraps a caller-facing reason why a project cannot be stored.
var ErrInvalid = errors.New("invalid project")

// ErrNotAllowed means the caller may not change this project.
var ErrNotAllowed = errors.New("only the project's creator or an admin/supervisor may change it")

// Department is one department of a project, as far as the caller can see it.
type Department struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Project is one stored project.
type Project struct {
	Key           string       `json:"key"`
	Name          string       `json:"name"`
	Description   string       `json:"description"`
	Repository    string       `json:"repository"`
	TicketProject string       `json:"ticket_project"`
	Departments   []Department `json:"departments"`
	CreatedAt     time.Time    `json:"created_at"`
	UpdatedAt     time.Time    `json:"updated_at"`
}

// Change is a set_project call: nil fields keep their stored value (on a new project
// they start empty); Departments are ids or names.
type Change struct {
	Key           string
	Name          *string
	Description   *string
	Repository    *string
	TicketProject *string
	Departments   *[]string
}

// Service reads and writes projects.
type Service struct{ db *db.DB }

// New returns a Service.
func New(database *db.DB) *Service { return &Service{db: database} }

const selectProject = `
	select p.key, p.name, p.description, p.repository, p.ticket_project, p.created_at, p.updated_at,
	       coalesce((select jsonb_agg(jsonb_build_object('id', d.id, 'name', d.name) order by d.name)
	                 from public.departments d where d.id = any(p.department_ids)), '[]'::jsonb)
	from public.projects p`

func scanProject(row pgx.Row) (Project, error) {
	var p Project
	var depts []byte
	if err := row.Scan(&p.Key, &p.Name, &p.Description, &p.Repository, &p.TicketProject, &p.CreatedAt, &p.UpdatedAt, &depts); err != nil {
		return Project{}, err
	}
	if err := json.Unmarshal(depts, &p.Departments); err != nil {
		return Project{}, fmt.Errorf("decode departments: %w", err)
	}
	return p, nil
}

// List returns every project, by key.
func (s *Service) List(ctx context.Context, claimsJSON string) ([]Project, error) {
	var out []Project
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, selectProject+` order by lower(p.key)`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			p, err := scanProject(rows)
			if err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	return out, err
}

// Get returns the project with key (ignoring case).
func (s *Service) Get(ctx context.Context, claimsJSON, key string) (Project, error) {
	var p Project
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var err error
		p, err = scanProject(tx.QueryRow(ctx, selectProject+` where lower(p.key) = lower($1)`, strings.TrimSpace(key)))
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, ErrNotFound
	}
	return p, err
}

// Set creates the project or changes the given fields of an existing one, and audits
// it. It returns the stored project.
func (s *Service) Set(ctx context.Context, claimsJSON string, c Change) (Project, error) {
	key := strings.TrimSpace(c.Key)
	if key == "" {
		return Project{}, fmt.Errorf("%w: key is required", ErrInvalid)
	}
	var out Project
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var deptIDs []string
		if c.Departments != nil {
			var err error
			if deptIDs, err = resolveDepartments(ctx, tx, *c.Departments); err != nil {
				return err
			}
		}
		var id string
		var created bool
		err := tx.QueryRow(ctx, `select id::text from public.projects where lower(key) = lower($1)`, key).Scan(&id)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			created = true
			if err := tx.QueryRow(ctx, `
				insert into public.projects (key, name, description, repository, ticket_project, department_ids)
				values ($1, coalesce($2, ''), coalesce($3, ''), coalesce($4, ''), coalesce($5, ''), coalesce($6::uuid[], '{}'))
				returning id::text
			`, key, c.Name, c.Description, c.Repository, c.TicketProject, deptIDs).Scan(&id); err != nil {
				return err
			}
		case err != nil:
			return err
		default:
			tag, err := tx.Exec(ctx, `
				update public.projects set
				  key = $2,
				  name = coalesce($3, name), description = coalesce($4, description),
				  repository = coalesce($5, repository), ticket_project = coalesce($6, ticket_project),
				  department_ids = coalesce($7::uuid[], department_ids), updated_at = now()
				where id = $1::uuid
			`, id, key, c.Name, c.Description, c.Repository, c.TicketProject, deptIDs)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return ErrNotAllowed
			}
		}
		action := "update"
		if created {
			action = "create"
		}
		if _, err := tx.Exec(ctx, `select audit.log_event('project', $1::uuid, $2, jsonb_build_object('key', $3::text))`, id, action, key); err != nil {
			return fmt.Errorf("audit: %w", err)
		}
		out, err = scanProject(tx.QueryRow(ctx, selectProject+` where p.id = $1::uuid`, id))
		return err
	})
	if err != nil {
		return Project{}, mapError(err)
	}
	return out, nil
}

// Delete removes the project (not its documents, not anyone's memory).
func (s *Service) Delete(ctx context.Context, claimsJSON, key string) error {
	err := s.db.WithUser(ctx, claimsJSON, func(tx pgx.Tx) error {
		var id string
		if err := tx.QueryRow(ctx, `select id::text from public.projects where lower(key) = lower($1)`, strings.TrimSpace(key)).Scan(&id); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `delete from public.projects where id = $1::uuid`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotAllowed
		}
		_, err = tx.Exec(ctx, `select audit.log_event('project', $1::uuid, 'delete', jsonb_build_object('key', $2::text))`, id, strings.TrimSpace(key))
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return mapError(err)
}

// resolveDepartments turns ids or names into ids of departments the caller can see.
func resolveDepartments(ctx context.Context, tx pgx.Tx, refs []string) ([]string, error) {
	ids := make([]string, 0, len(refs))
	seen := map[string]bool{}
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		var id string
		err := tx.QueryRow(ctx, `
			select id::text from public.departments
			where id::text = $1 or lower(name) = lower($1)
			order by (id::text = $1) desc limit 1
		`, ref).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: unknown department %q (see list_departments)", ErrInvalid, ref)
		}
		if err != nil {
			return nil, err
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// mapError turns database refusals into the package's caller-facing errors.
func mapError(err error) error {
	if err == nil || errors.Is(err, ErrInvalid) || errors.Is(err, ErrNotAllowed) || errors.Is(err, ErrNotFound) {
		return err
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "projects_key_idx"):
		return fmt.Errorf("%w: another project already has this key", ErrInvalid)
	case strings.Contains(msg, "violates check constraint"):
		return fmt.Errorf("%w: a field is too long (name 200, description 2000, repository 500, ticket project 200 characters, at most 20 departments)", ErrInvalid)
	case strings.Contains(msg, "row-level security"):
		return ErrNotAllowed
	}
	return err
}
