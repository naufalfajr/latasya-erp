package company

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/naufal/latasya-erp/internal/audit"
)

var businessZone = time.FixedZone("WIB", 7*60*60)

func lockedThrough(ctx context.Context, q queryer) (string, error) {
	var date string
	err := q.QueryRowContext(ctx, "SELECT COALESCE(books_locked_through,'') FROM company_profile WHERE id=1").Scan(&date)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("get book lock: %w", err)
	}
	return date, nil
}

// LockedThrough returns the last locked day as YYYY-MM-DD, or "" when the books are open.
func (m *Module) LockedThrough(ctx context.Context) (string, error) {
	return lockedThrough(ctx, m.db)
}

// LockBooks moves the lock to date, forward or back. An empty date removes it.
func (m *Module) LockBooks(ctx context.Context, actor Actor, date string) error {
	if err := requireManager(actor); err != nil {
		return err
	}
	if date != "" {
		if _, err := time.Parse(time.DateOnly, date); err != nil {
			return &ValidationError{Fields: map[string]string{"locked_through": "Enter a valid date"}}
		}
		if date >= time.Now().In(businessZone).Format(time.DateOnly) {
			return &ValidationError{Fields: map[string]string{"locked_through": "Choose a date before today, or new entries would be blocked"}}
		}
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin book lock: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE company_profile SET id=id WHERE id=1"); err != nil {
		return fmt.Errorf("lock company profile: %w", err)
	}
	old, err := lockedThrough(ctx, tx)
	if err != nil {
		return err
	}
	if old == date {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO company_profile (id,books_locked_through) VALUES (1,NULLIF(?,''))
		ON CONFLICT(id) DO UPDATE SET books_locked_through=excluded.books_locked_through`, date); err != nil {
		return fmt.Errorf("set book lock: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit book lock: %w", err)
	}
	audit.Log(ctx, m.db, audit.Event{Action: "book_lock.update", TargetType: "book_lock", TargetID: 1, TargetLabel: date, ActorID: int64(actor.UserID),
		Metadata: map[string]any{"before": map[string]any{"locked_through": old}, "after": map[string]any{"locked_through": date}}})
	return nil
}

// LockConflict reports why a journal on any of these dates may not be written,
// or "" when all are open. Every journal write must call it inside its
// transaction, after the transaction's first write: reading first makes a
// concurrent writer fail with SQLITE_BUSY. An unreadable date counts as locked: comparing it as text could
// let it slip past the lock.
func LockConflict(ctx context.Context, tx *sql.Tx, dates ...string) (string, error) {
	locked, err := lockedThrough(ctx, tx)
	if err != nil || locked == "" {
		return "", err
	}
	for _, date := range dates {
		if _, err := time.Parse(time.DateOnly, date); err != nil {
			return fmt.Sprintf("date %q must be YYYY-MM-DD while books are locked through %s", date, locked), nil
		}
		if date <= locked {
			return fmt.Sprintf("books are locked through %s, so nothing dated %s can be added or changed. Use a later date, or ask an admin to move the book lock", locked, date), nil
		}
	}
	return "", nil
}
