// Package logging sets up structured JSON logs. Every log line written with a
// request's context automatically carries that request's ID, so one grep (or
// one Loki query) shows everything a single request did, on every service.
package logging

import (
	"context"
	"log/slog"
	"os"

	"github.com/AniketChaudhri/issue-tracker/internal/reqctx"
)

func New(service, node string) *slog.Logger {
	h := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})
	return slog.New(contextHandler{h}).With("service", service, "node", node)
}

// contextHandler adds request_id and user from the context to every record.
type contextHandler struct{ slog.Handler }

func (h contextHandler) Handle(ctx context.Context, r slog.Record) error {
	if id := reqctx.RequestID(ctx); id != "" {
		r.AddAttrs(slog.String("request_id", id))
	}
	if u, ok := reqctx.UserFrom(ctx); ok {
		r.AddAttrs(slog.String("user", u.Login))
	}
	return h.Handler.Handle(ctx, r)
}

func (h contextHandler) WithAttrs(a []slog.Attr) slog.Handler {
	return contextHandler{h.Handler.WithAttrs(a)}
}

func (h contextHandler) WithGroup(name string) slog.Handler {
	return contextHandler{h.Handler.WithGroup(name)}
}
