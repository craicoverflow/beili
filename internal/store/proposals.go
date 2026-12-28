package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/craicoverflow/beili/internal/models"
	"github.com/google/uuid"
)

// MaxPendingProposals bounds how many proposals can await review, so a
// misbehaving MCP client cannot fill the database.
const MaxPendingProposals = 100

var (
	// ErrTooManyProposals is returned by Create when the cap is reached.
	ErrTooManyProposals = errors.New("too many pending proposals")
	// ErrProposalNotFound is returned when no proposal has the given ID.
	ErrProposalNotFound = errors.New("proposal not found")
)

const proposalColumns = `id, kind, meal_id, base_updated_at, summary, payload, created_at`

// ProposalStore handles all database operations for proposals.
type ProposalStore struct {
	db *sql.DB
}

// NewProposalStore creates a new ProposalStore backed by the given database.
func NewProposalStore(db *sql.DB) *ProposalStore {
	return &ProposalStore{db: db}
}

// Create inserts a proposal, setting its ID and CreatedAt. It returns
// ErrTooManyProposals if MaxPendingProposals are already pending.
func (s *ProposalStore) Create(ctx context.Context, p *models.Proposal) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var pending int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM proposals`).Scan(&pending); err != nil {
		return fmt.Errorf("count proposals: %w", err)
	}
	if pending >= MaxPendingProposals {
		return ErrTooManyProposals
	}

	p.ID = uuid.New().String()
	p.CreatedAt = time.Now().UTC()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO proposals (`+proposalColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.Kind, p.MealID, p.BaseUpdatedAt, p.Summary, p.Payload, p.CreatedAt,
	); err != nil {
		return fmt.Errorf("insert proposal: %w", err)
	}
	return tx.Commit()
}

// List returns all pending proposals, newest first.
func (s *ProposalStore) List(ctx context.Context) ([]models.Proposal, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+proposalColumns+` FROM proposals ORDER BY created_at DESC, rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []models.Proposal
	for rows.Next() {
		p, err := scanProposal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// Count returns the number of pending proposals.
func (s *ProposalStore) Count(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM proposals`).Scan(&n)
	return n, err
}

// GetByID returns one proposal, or ErrProposalNotFound.
func (s *ProposalStore) GetByID(ctx context.Context, id string) (*models.Proposal, error) {
	p, err := scanProposal(s.db.QueryRowContext(ctx,
		`SELECT `+proposalColumns+` FROM proposals WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrProposalNotFound
	}
	return p, err
}

// Delete removes a proposal, or returns ErrProposalNotFound.
func (s *ProposalStore) Delete(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM proposals WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrProposalNotFound
	}
	return nil
}

func scanProposal(row interface{ Scan(...any) error }) (*models.Proposal, error) {
	var p models.Proposal
	if err := row.Scan(&p.ID, &p.Kind, &p.MealID, &p.BaseUpdatedAt, &p.Summary, &p.Payload, &p.CreatedAt); err != nil {
		return nil, err
	}
	return &p, nil
}
