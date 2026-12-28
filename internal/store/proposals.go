package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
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
	// ErrStaleProposal is returned when the meal changed after it was reviewed.
	ErrStaleProposal = errors.New("meal has changed since the proposal was reviewed")
	// ErrMealNotFound is returned when an edit's meal no longer exists.
	ErrMealNotFound = errors.New("meal not found")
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
	defer func() { _ = tx.Rollback() }()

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
	defer func() { _ = rows.Close() }()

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

// ApplyEditPayload applies a proposed edit to meal and reports whether the
// ingredient list changed.
func ApplyEditPayload(meal *models.Meal, payload models.EditProposalPayload) (ingredientsChanged bool) {
	setIf(&meal.Name, payload.Name)
	setIf(&meal.Description, payload.Description)
	setIf(&meal.Category, payload.Category)
	setIf(&meal.MealTypes, payload.MealTypes)
	setIf(&meal.Cuisine, payload.Cuisine)
	setIf(&meal.Notes, payload.Notes)
	setIf(&meal.Instructions, payload.Instructions)
	if payload.Ingredients != nil {
		ingredientsChanged = !slices.Equal(meal.Ingredients, *payload.Ingredients)
		meal.Ingredients = *payload.Ingredients
	}
	if payload.PrepTime != nil {
		meal.PrepTime = payload.PrepTime
	}
	if payload.CookTime != nil {
		meal.CookTime = payload.CookTime
	}
	if payload.Servings != nil {
		meal.Servings = payload.Servings
	}
	for _, field := range payload.Clear {
		switch field {
		case "prep_time":
			meal.PrepTime = nil
		case "cook_time":
			meal.CookTime = nil
		case "servings":
			meal.Servings = nil
		}
	}
	return ingredientsChanged
}

func setIf[T any](dst, src *T) {
	if src != nil {
		*dst = *src
	}
}

// ApproveEditUpdate applies an edit proposal to its meal in place and removes
// the proposal. expectedUpdatedAt is the meal's UpdatedAt as the reviewer saw
// it. The returned meal carries its own columns only, not sources or ratings.
func (s *ProposalStore) ApproveEditUpdate(ctx context.Context, proposalID string, expectedUpdatedAt time.Time) (*models.Meal, error) {
	var meal *models.Meal
	err := s.approve(ctx, proposalID, models.ProposalKindEdit, func(tx *sql.Tx, p *models.Proposal) error {
		var err error
		if meal, err = editedMeal(ctx, tx, p, expectedUpdatedAt); err != nil {
			return err
		}
		if meal.Category == "" {
			meal.Category = models.CategoryMain
		}
		meal.UpdatedAt = time.Now().UTC()
		if _, err := tx.ExecContext(ctx, `
			UPDATE meals SET
				name = ?, description = ?, category = ?, meal_types = ?, cuisine = ?,
				prep_time = ?, cook_time = ?, servings = ?, ingredients = ?, shopping_names = ?,
				instructions = ?, notes = ?, updated_at = ?
			WHERE id = ?`,
			meal.Name, meal.Description, string(meal.Category), meal.MealTypes, meal.Cuisine,
			meal.PrepTime, meal.CookTime, meal.Servings, meal.Ingredients, meal.ShoppingNames,
			meal.Instructions, meal.Notes, meal.UpdatedAt,
			meal.ID,
		); err != nil {
			return fmt.Errorf("update meal: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return meal, nil
}

// ApproveEditFork saves an edit proposal as a new fork of its meal, leaving the
// original untouched, and removes the proposal. expectedUpdatedAt is as for
// ApproveEditUpdate.
func (s *ProposalStore) ApproveEditFork(ctx context.Context, proposalID string, expectedUpdatedAt time.Time) (*models.Meal, error) {
	var fork *models.Meal
	err := s.approve(ctx, proposalID, models.ProposalKindEdit, func(tx *sql.Tx, p *models.Proposal) error {
		var err error
		if fork, err = editedMeal(ctx, tx, p, expectedUpdatedAt); err != nil {
			return err
		}
		sources, err := copySources(ctx, tx, fork.ID)
		if err != nil {
			return fmt.Errorf("copy sources: %w", err)
		}
		parentID := fork.ID
		fork.ParentMealID = &parentID
		return insertMealTx(ctx, tx, fork, sources)
	})
	if err != nil {
		return nil, err
	}
	return fork, nil
}

// ApproveImport saves meal and sources, as reviewed, and removes the import
// proposal they came from.
func (s *ProposalStore) ApproveImport(ctx context.Context, proposalID string, meal *models.Meal, sources []models.Source) error {
	return s.approve(ctx, proposalID, models.ProposalKindImport, func(tx *sql.Tx, _ *models.Proposal) error {
		return insertMealTx(ctx, tx, meal, sources)
	})
}

// approve removes the proposal and runs write in one transaction, so both
// happen or neither does.
func (s *ProposalStore) approve(ctx context.Context, id string, kind models.ProposalKind, write func(*sql.Tx, *models.Proposal) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// db.Open sets this on one pooled connection only. Without it a second,
	// simultaneous approval fails as busy instead of waiting its turn.
	if _, err := tx.ExecContext(ctx, `PRAGMA busy_timeout=5000`); err != nil {
		return err
	}

	// Deleting first takes the write lock before anything is read, and means
	// only one of two approvals can find the row.
	p := &models.Proposal{ID: id, Kind: kind}
	err = tx.QueryRowContext(ctx,
		`DELETE FROM proposals WHERE id = ? AND kind = ? RETURNING meal_id, base_updated_at, summary, payload`,
		id, kind,
	).Scan(&p.MealID, &p.BaseUpdatedAt, &p.Summary, &p.Payload)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrProposalNotFound
	}
	if err != nil {
		return fmt.Errorf("take proposal: %w", err)
	}

	if err := write(tx, p); err != nil {
		return err
	}
	return tx.Commit()
}

// editedMeal loads the meal an edit proposal refers to, checks it is unchanged,
// and returns it with the proposal applied.
func editedMeal(ctx context.Context, tx *sql.Tx, p *models.Proposal, expectedUpdatedAt time.Time) (*models.Meal, error) {
	if p.MealID == nil {
		return nil, ErrMealNotFound
	}
	meal, err := scanMeal(tx.QueryRowContext(ctx, `
		SELECT id, name, description, category, meal_types, cuisine,
		       prep_time, cook_time, servings, ingredients, shopping_names, instructions, image_url, notes,
		       created_at, updated_at
		FROM meals WHERE id = ?`, *p.MealID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMealNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load meal: %w", err)
	}
	if !meal.UpdatedAt.Equal(expectedUpdatedAt) {
		return nil, ErrStaleProposal
	}
	payload, err := p.EditPayload()
	if err != nil {
		return nil, err
	}
	// ShoppingNames runs parallel to Ingredients, so it no longer lines up.
	if ApplyEditPayload(meal, *payload) {
		meal.ShoppingNames = nil
	}
	return meal, nil
}

// copySources returns a meal's sources without their identifiers, ready to be
// inserted against another meal.
func copySources(ctx context.Context, tx *sql.Tx, mealID string) ([]models.Source, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT type, title, url, page_reference, notes FROM sources WHERE meal_id = ? ORDER BY created_at, rowid`, mealID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []models.Source
	for rows.Next() {
		var src models.Source
		if err := rows.Scan(&src.Type, &src.Title, &src.URL, &src.PageReference, &src.Notes); err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	return out, rows.Err()
}

func scanProposal(row interface{ Scan(...any) error }) (*models.Proposal, error) {
	var p models.Proposal
	if err := row.Scan(&p.ID, &p.Kind, &p.MealID, &p.BaseUpdatedAt, &p.Summary, &p.Payload, &p.CreatedAt); err != nil {
		return nil, err
	}
	return &p, nil
}
