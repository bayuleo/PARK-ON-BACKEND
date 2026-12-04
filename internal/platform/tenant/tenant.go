// Package tenant membawa ID tenant aktif di context request.
// Lapisan db memakai nilai ini untuk `SET LOCAL app.tenant_id` (Row-Level Security).
package tenant

import (
	"context"
	"errors"
	"regexp"
)

type ctxKey struct{}

// ErrMissing dikembalikan jika request tidak membawa tenant. RLS bersifat fail-closed,
// jadi query tanpa tenant tidak akan melihat data apa pun; error ini membuatnya terlihat lebih awal.
var ErrMissing = errors.New("tenant tidak ada di context")

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// With menyimpan ID tenant. ID harus UUID huruf kecil.
func With(ctx context.Context, id string) (context.Context, error) {
	if !uuidRe.MatchString(id) {
		return ctx, errors.New("tenant id bukan UUID huruf kecil")
	}
	return context.WithValue(ctx, ctxKey{}, id), nil
}

func From(ctx context.Context) (string, error) {
	id, ok := ctx.Value(ctxKey{}).(string)
	if !ok || id == "" {
		return "", ErrMissing
	}
	return id, nil
}
