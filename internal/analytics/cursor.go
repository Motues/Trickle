package analytics

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
)

// Keyset cursors are opaque to API clients: base64url-encoded JSON carrying
// the sort key of the last returned row. Events sort by (created_at, id) and
// sessions by (last_at, session_id); both use descending order.
type eventCursor struct {
	CreatedAt int64 `json:"t"`
	ID        int64 `json:"i"`
}

type sessionCursor struct {
	LastAt int64  `json:"t"`
	ID     string `json:"i"`
}

func encodeEventCursor(createdAt, id int64) string {
	b, _ := json.Marshal(eventCursor{CreatedAt: createdAt, ID: id})
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeEventCursor(raw string) (eventCursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return eventCursor{}, fmt.Errorf("%w: invalid event cursor", ErrInvalid)
	}
	var c eventCursor
	if err := json.Unmarshal(b, &c); err != nil || c.ID <= 0 || c.CreatedAt <= 0 {
		return eventCursor{}, fmt.Errorf("%w: invalid event cursor", ErrInvalid)
	}
	return c, nil
}

func encodeSessionCursor(lastAt int64, id string) string {
	b, _ := json.Marshal(sessionCursor{LastAt: lastAt, ID: id})
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeSessionCursor(raw string) (sessionCursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return sessionCursor{}, fmt.Errorf("%w: invalid session cursor", ErrInvalid)
	}
	var c sessionCursor
	if err := json.Unmarshal(b, &c); err != nil || c.ID == "" || c.LastAt < 0 {
		return sessionCursor{}, fmt.Errorf("%w: invalid session cursor", ErrInvalid)
	}
	return c, nil
}
