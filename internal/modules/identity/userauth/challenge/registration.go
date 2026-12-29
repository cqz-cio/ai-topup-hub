package challenge

import "context"

// The public X entry identifies a signup path, never a geographic or login claim.
// Bind it to the expiring, single-use email verification rather than a browser cookie.
type xRegistrationKey struct{}

func WithXRegistration(ctx context.Context) context.Context {
	return context.WithValue(ctx, xRegistrationKey{}, true)
}

func IsXRegistration(ctx context.Context) bool {
	x, _ := ctx.Value(xRegistrationKey{}).(bool)
	return x
}
