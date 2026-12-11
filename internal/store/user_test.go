package store

import (
	"context"
	"errors"
	"testing"
)

func TestUserCRUD(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	u, err := st.CreateUser(ctx, "admin", "hash-1", "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if u.ID == "" || u.Role != "admin" {
		t.Fatalf("created user = %+v", u)
	}

	byName, err := st.GetUserByUsername(ctx, "admin")
	if err != nil {
		t.Fatalf("GetUserByUsername: %v", err)
	}
	if byName.ID != u.ID {
		t.Errorf("GetUserByUsername returned %q, want %q", byName.ID, u.ID)
	}

	byID, err := st.GetUserByID(ctx, u.ID)
	if err != nil {
		t.Fatalf("GetUserByID: %v", err)
	}
	if byID.Username != "admin" {
		t.Errorf("username = %q", byID.Username)
	}

	if _, err := st.CreateUser(ctx, "admin", "hash-2", "user"); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate CreateUser = %v, want ErrConflict", err)
	}

	if err := st.UpdateUserPassword(ctx, u.ID, "hash-3"); err != nil {
		t.Fatalf("UpdateUserPassword: %v", err)
	}
	updated, err := st.GetUserByID(ctx, u.ID)
	if err != nil {
		t.Fatalf("GetUserByID: %v", err)
	}
	if updated.PasswordHash != "hash-3" {
		t.Errorf("password hash = %q, want hash-3", updated.PasswordHash)
	}

	n, err := st.CountUsers(ctx)
	if err != nil {
		t.Fatalf("CountUsers: %v", err)
	}
	if n != 1 {
		t.Errorf("CountUsers = %d, want 1", n)
	}
}

func TestUserNotFoundAndValidation(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	if _, err := st.GetUserByUsername(ctx, "nobody"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetUserByUsername missing = %v, want ErrNotFound", err)
	}
	if _, err := st.GetUserByID(ctx, "nobody"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetUserByID missing = %v, want ErrNotFound", err)
	}
	if err := st.UpdateUserPassword(ctx, "nobody", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdateUserPassword missing = %v, want ErrNotFound", err)
	}

	if _, err := st.CreateUser(ctx, "", "hash", "admin"); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty username = %v, want ErrInvalid", err)
	}
	if _, err := st.CreateUser(ctx, "x", "", "admin"); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty hash = %v, want ErrInvalid", err)
	}
}
