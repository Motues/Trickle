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

func TestUpdateUsername(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	first, err := st.CreateUser(ctx, "admin", "hash-1", "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := st.CreateUser(ctx, "taken", "hash-2", "admin"); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	if err := st.UpdateUsername(ctx, first.ID, "  renamed  "); err != nil {
		t.Fatalf("UpdateUsername: %v", err)
	}
	updated, err := st.GetUserByID(ctx, first.ID)
	if err != nil {
		t.Fatalf("GetUserByID: %v", err)
	}
	if updated.Username != "renamed" {
		t.Errorf("username = %q, want renamed", updated.Username)
	}
	if updated.UpdatedAt < first.UpdatedAt {
		t.Errorf("updated_at went backwards: %d < %d", updated.UpdatedAt, first.UpdatedAt)
	}

	if err := st.UpdateUsername(ctx, first.ID, "taken"); !errors.Is(err, ErrConflict) {
		t.Errorf("duplicate username = %v, want ErrConflict", err)
	}
	if err := st.UpdateUsername(ctx, first.ID, ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty username = %v, want ErrInvalid", err)
	}
	if err := st.UpdateUsername(ctx, "nobody", "other"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing user = %v, want ErrNotFound", err)
	}
}

func TestMustChangePasswordFlag(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	flagged, err := st.CreateUserWithPasswordChange(ctx, "first", "hash-1", "admin", true)
	if err != nil {
		t.Fatalf("CreateUserWithPasswordChange: %v", err)
	}
	if !flagged.MustChangePassword {
		t.Fatal("created user did not report MustChangePassword")
	}
	got, err := st.GetUserByUsername(ctx, "first")
	if err != nil {
		t.Fatalf("GetUserByUsername: %v", err)
	}
	if !got.MustChangePassword {
		t.Fatal("persisted user lost MustChangePassword")
	}

	normal, err := st.CreateUser(ctx, "normal", "hash-2", "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if normal.MustChangePassword {
		t.Fatal("normal CreateUser set MustChangePassword")
	}

	if err := st.UpdateUserPassword(ctx, flagged.ID, "hash-3"); err != nil {
		t.Fatalf("UpdateUserPassword: %v", err)
	}
	after, err := st.GetUserByID(ctx, flagged.ID)
	if err != nil {
		t.Fatalf("GetUserByID: %v", err)
	}
	if after.MustChangePassword || after.PasswordHash != "hash-3" {
		t.Fatalf("after password update = %+v, want flag cleared", after)
	}
}
