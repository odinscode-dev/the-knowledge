package httpapi

import (
	"context"
	"errors"
	"log/slog"

	"github.com/odinscode-dev/the-knowledge/internal/mcp"
	"github.com/odinscode-dev/the-knowledge/internal/project"
)

// mcpProjectAdapter implements mcp.ProjectStore on internal/project. The
// policies of migration 0058 decide who may change a project; this translates types
// and keeps internal errors away from the model.
type mcpProjectAdapter struct {
	svc    *project.Service
	logger *slog.Logger
}

func (a mcpProjectAdapter) List(ctx context.Context, claimsJSON string) ([]mcp.Project, error) {
	list, err := a.svc.List(ctx, claimsJSON)
	if err != nil {
		return nil, a.safe("list", err)
	}
	out := make([]mcp.Project, len(list))
	for i, p := range list {
		out[i] = toMCPProject(p)
	}
	return out, nil
}

func (a mcpProjectAdapter) Get(ctx context.Context, claimsJSON, key string) (mcp.Project, bool, error) {
	p, err := a.svc.Get(ctx, claimsJSON, key)
	if errors.Is(err, project.ErrNotFound) {
		return mcp.Project{}, false, nil
	}
	if err != nil {
		return mcp.Project{}, false, a.safe("read", err)
	}
	return toMCPProject(p), true, nil
}

func (a mcpProjectAdapter) Set(ctx context.Context, claimsJSON string, c mcp.ProjectChange) (mcp.Project, error) {
	p, err := a.svc.Set(ctx, claimsJSON, project.Change{
		Key: c.Key, Name: c.Name, Description: c.Description, Repository: c.Repository,
		TicketProject: c.TicketProject, Departments: c.Departments,
	})
	if err != nil {
		return mcp.Project{}, a.safe("store", err)
	}
	return toMCPProject(p), nil
}

func (a mcpProjectAdapter) Delete(ctx context.Context, claimsJSON, key string) error {
	if err := a.svc.Delete(ctx, claimsJSON, key); err != nil {
		return a.safe("delete", err)
	}
	return nil
}

func (a mcpProjectAdapter) safe(op string, err error) error {
	if errors.Is(err, project.ErrInvalid) || errors.Is(err, project.ErrNotFound) || errors.Is(err, project.ErrNotAllowed) {
		return err
	}
	a.logger.Error("project "+op+" failed", "err", err)
	return errors.New("internal error in the projects")
}

func toMCPProject(p project.Project) mcp.Project {
	depts := make([]mcp.ProjectDepartment, len(p.Departments))
	for i, d := range p.Departments {
		depts[i] = mcp.ProjectDepartment{ID: d.ID, Name: d.Name}
	}
	return mcp.Project{
		Key: p.Key, Name: p.Name, Description: p.Description, Repository: p.Repository,
		TicketProject: p.TicketProject, Departments: depts, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}
