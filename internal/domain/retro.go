package domain

import "time"

type RetroPhase string

const (
	PhaseCollect    RetroPhase = "collect"
	PhaseGrouping   RetroPhase = "grouping"
	PhaseVoting     RetroPhase = "voting"
	PhaseDiscussion RetroPhase = "discussion"
	PhaseResults    RetroPhase = "results"
)

type ColumnKind string

const (
	ColumnRegular ColumnKind = "regular"
	ColumnKudos   ColumnKind = "kudos"
)

type Retrospective struct {
	ID                  ID
	TeamID              ID
	Title               string
	Phase               RetroPhase
	FacilitatorMemberID ID
	CreatedAt           time.Time
	Timer               RetroTimer
}

type RetroTimer struct {
	Phase           RetroPhase
	ThemeID         ID
	EndAtMillis     int64
	RemainingMillis int64
}

func (t RetroTimer) Active() bool {
	return t.Phase == PhaseCollect || t.Phase == PhaseDiscussion
}

func (t RetroTimer) Running() bool {
	return t.Active() && t.EndAtMillis > 0
}

type RetroColumn struct {
	ID       ID
	Title    string
	TitleKey string
	Kind     ColumnKind
	Position int
}

type Card struct {
	ID        ID
	RetroID   ID
	ColumnID  ID
	Body      string
	OwnerTag  string
	Position  *int
	VoteCount *int
}

type EntryOwnerTag struct {
	ID       ID
	OwnerTag string
}

type Theme struct {
	ID        ID
	RetroID   ID
	ColumnID  ID
	Title     string
	Position  int
	Cards     []Card
	VoteCount *int
}

type Kudos struct {
	ID                ID
	RetroID           ID
	ColumnID          ID
	RecipientMemberID ID
	RecipientName     string
	RecipientColor    string
	Message           string
	VoteCount         int
	OwnerTag          string
	Position          int
}

type ActionItem struct {
	ID                       ID
	TeamID                   ID
	RetroID                  ID
	Body                     string
	ResponsibleMemberID      ID
	ResponsibleName          string
	ResponsibleArchived      bool
	Completed                bool
	CreatedAt                time.Time
	RetroTitle               string
	RetroCreatedAt           time.Time
	RetroPhase               RetroPhase
	RetroFacilitatorMemberID ID
	Number                   int
}

type RetroBoard struct {
	Retro       Retrospective
	Columns     []RetroColumn
	Cards       []Card
	Themes      []Theme
	CardCounts  map[ID]int
	Kudos       []Kudos
	KudosCount  int
	ActionItems []ActionItem
}
