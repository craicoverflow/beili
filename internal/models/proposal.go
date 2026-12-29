package models

import (
	"encoding/json"
	"fmt"
	"time"
)

// ProposalKind says what a proposal would do if approved.
type ProposalKind string

const (
	// ProposalKindEdit changes an existing meal.
	ProposalKindEdit ProposalKind = "edit"
	// ProposalKindImport adds a new meal.
	ProposalKindImport ProposalKind = "import"
	// ProposalKindShopping adds the plan's ingredients to the shopping list.
	ProposalKindShopping ProposalKind = "shopping"
)

// Proposal is a change waiting for a person to approve or reject it.
type Proposal struct {
	ID   string
	Kind ProposalKind
	// MealID and BaseUpdatedAt are set for edits only. BaseUpdatedAt is the
	// meal's UpdatedAt at proposal time, so a later change can be detected.
	MealID        *string
	BaseUpdatedAt *time.Time
	Summary       string
	// Payload is JSON: an EditProposalPayload, ImportProposalPayload or
	// ShoppingProposalPayload according to Kind.
	Payload   string
	CreatedAt time.Time
}

// SetPayload marshals v into Payload.
func (p *Proposal) SetPayload(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("marshal proposal payload: %w", err)
	}
	p.Payload = string(b)
	return nil
}

// EditPayload unmarshals the payload of an edit proposal.
func (p *Proposal) EditPayload() (*EditProposalPayload, error) {
	var v EditProposalPayload
	if err := p.unmarshalPayload(ProposalKindEdit, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

// ImportPayload unmarshals the payload of an import proposal.
func (p *Proposal) ImportPayload() (*ImportProposalPayload, error) {
	var v ImportProposalPayload
	if err := p.unmarshalPayload(ProposalKindImport, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

// ShoppingPayload unmarshals the payload of a shopping proposal.
func (p *Proposal) ShoppingPayload() (*ShoppingProposalPayload, error) {
	var v ShoppingProposalPayload
	if err := p.unmarshalPayload(ProposalKindShopping, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

func (p *Proposal) unmarshalPayload(kind ProposalKind, v any) error {
	if p.Kind != kind {
		return fmt.Errorf("proposal is %q, not %q", p.Kind, kind)
	}
	if err := json.Unmarshal([]byte(p.Payload), v); err != nil {
		return fmt.Errorf("unmarshal %s proposal payload: %w", kind, err)
	}
	return nil
}

// EditProposalPayload holds the fields an edit would change. A nil pointer
// leaves the field alone, while a pointer to an empty value blanks it.
type EditProposalPayload struct {
	Name         *string     `json:"name,omitempty"`
	Description  *string     `json:"description,omitempty"`
	Category     *Category   `json:"category,omitempty"`
	MealTypes    *MealTypes  `json:"meal_types,omitempty"`
	Cuisine      *string     `json:"cuisine,omitempty"`
	PrepTime     *int        `json:"prep_time,omitempty"`
	CookTime     *int        `json:"cook_time,omitempty"`
	Servings     *int        `json:"servings,omitempty"`
	Notes        *string     `json:"notes,omitempty"`
	Ingredients  *StringList `json:"ingredients,omitempty"`
	Instructions *StringList `json:"instructions,omitempty"`
	// Clear names the numeric fields to unset ("prep_time", "cook_time",
	// "servings"), which a nil pointer cannot express.
	Clear []string `json:"clear,omitempty"`
}

// ImportProposalPayload holds the new meal an import would create.
type ImportProposalPayload struct {
	Name         string          `json:"name"`
	Description  string          `json:"description,omitempty"`
	Category     Category        `json:"category,omitempty"`
	MealTypes    MealTypes       `json:"meal_types,omitempty"`
	Cuisine      string          `json:"cuisine,omitempty"`
	PrepTime     *int            `json:"prep_time,omitempty"`
	CookTime     *int            `json:"cook_time,omitempty"`
	Servings     *int            `json:"servings,omitempty"`
	Ingredients  []string        `json:"ingredients,omitempty"`
	Instructions []string        `json:"instructions,omitempty"`
	ImageURL     string          `json:"image_url,omitempty"`
	Notes        string          `json:"notes,omitempty"`
	Sources      ProposalSources `json:"sources,omitempty"`
}

// ShoppingProposalPayload holds the request for a shopping list. What to buy
// is worked out again from the plan when the proposal is reviewed.
type ShoppingProposalPayload struct {
	// StartDate and EndDate are the first and last day covered, as YYYY-MM-DD.
	StartDate string `json:"start_date"`
	EndDate   string `json:"end_date"`
	// Exclude names the ingredients to leave out.
	Exclude []string `json:"exclude,omitempty"`
	// Items is the combined list as it was, after the exclusions. It is only
	// for telling whether the plan has changed, never for deciding what to buy.
	Items []ShoppingProposalItem `json:"items"`
}

// ShoppingProposalItem is one line of the combined list.
type ShoppingProposalItem struct {
	Name string `json:"name"`
	// Needed is the amount as written, such as "1.5kg", and may be empty.
	Needed string `json:"needed"`
}

// ProposalSources is a []Source that serialises only what a proposer supplies,
// leaving out the database identifiers a source gains when it is saved.
type ProposalSources []Source

type proposalSource struct {
	Type          SourceType `json:"type"`
	Title         string     `json:"title,omitempty"`
	URL           string     `json:"url,omitempty"`
	PageReference string     `json:"page_reference,omitempty"`
	Notes         string     `json:"notes,omitempty"`
}

// MarshalJSON implements json.Marshaler.
func (ps ProposalSources) MarshalJSON() ([]byte, error) {
	out := make([]proposalSource, len(ps))
	for i, s := range ps {
		out[i] = proposalSource{s.Type, s.Title, s.URL, s.PageReference, s.Notes}
	}
	return json.Marshal(out)
}

// UnmarshalJSON implements json.Unmarshaler.
func (ps *ProposalSources) UnmarshalJSON(b []byte) error {
	var in []proposalSource
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	out := make(ProposalSources, len(in))
	for i, s := range in {
		out[i] = Source{Type: s.Type, Title: s.Title, URL: s.URL, PageReference: s.PageReference, Notes: s.Notes}
	}
	*ps = out
	return nil
}
