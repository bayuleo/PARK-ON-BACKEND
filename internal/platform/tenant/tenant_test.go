package tenant

import (
	"context"
	"errors"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	id := "0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
	ctx, err := With(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	got, err := From(ctx)
	if err != nil || got != id {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestRejectsBadID(t *testing.T) {
	for _, id := range []string{"", "abc", "0193A1B2-C3D4-7E5F-8A9B-0C1D2E3F4A5B", "'; drop table x; --"} {
		if _, err := With(context.Background(), id); err == nil {
			t.Errorf("%q seharusnya ditolak", id)
		}
	}
}

func TestMissing(t *testing.T) {
	if _, err := From(context.Background()); !errors.Is(err, ErrMissing) {
		t.Fatalf("seharusnya ErrMissing, dapat %v", err)
	}
}
