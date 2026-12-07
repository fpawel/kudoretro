package domain

import "time"

type RetroPhase string

const (
	PhaseCollect  RetroPhase = "collect"
	PhaseGrouping RetroPhase = "grouping"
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
}

type RetroColumn struct {
	ID       ID
	RetroID  ID
	Title    string
	Kind     ColumnKind
	Position int
}

type Card struct {
	ID            ID
	RetroID       ID
	ColumnID      ID
	Body          string
	EditTokenHash string
	Position      *int
}

type Kudos struct {
	ID                ID
	RetroID           ID
	ColumnID          ID
	RecipientMemberID ID
	RecipientName     string
	RecipientColor    string
	Message           string
	EditTokenHash     string
	Position          int
}

type KudosSummary struct {
	RecipientMemberID ID
	RecipientName     string
	Count             int
}

type RetroBoard struct {
	Retro        Retrospective
	Columns      []RetroColumn
	Cards        []Card
	CardCounts   map[ID]int
	Kudos        []Kudos
	KudosCount   int
	KudosSummary []KudosSummary
}
