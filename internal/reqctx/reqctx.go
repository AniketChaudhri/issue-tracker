// Package reqctx carries per-request values (request ID, authenticated user)
// through context.Context. Go has no ThreadLocal: values travel explicitly
// with the context that every function receives as its first argument.
package reqctx

import "context"

type key int

const (
	requestIDKey key = iota
	userKey
)

// User is the authenticated caller, set by the auth middleware.
type User struct {
	ID    int64
	Login string
}

func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey, id)
}

// RequestID returns the request ID, or "" outside a request.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

func WithUser(ctx context.Context, u User) context.Context {
	return context.WithValue(ctx, userKey, u)
}

// UserFrom returns the authenticated user and whether one is set.
func UserFrom(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(userKey).(User)
	return u, ok
}
