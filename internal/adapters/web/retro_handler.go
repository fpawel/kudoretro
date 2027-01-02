package web

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/fpawel/kudoretro/internal/adapters/sse"
	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
)

type retrospectivesPageData struct {
	TeamName         string
	CanManageTeam    bool
	Language         string
	UserName         string
	UserAvatar       app.Member
	Retros           []app.RetrospectiveListItem
	CurrentRetro     *app.RetrospectiveListItem
	CurrentCardCount int
	CanDeleteCurrent bool
	Members          []app.Member
	CSRF             string
	Messages         []string
	New              bool
	TitleDraft       string
	FacilitatorID    domain.ID
	AfterID          domain.ID
	AfterColumns     []domain.RetroColumn
	FacilitatorName  string
	TitleError       string
	FacilitatorError string
	Notice           string
}

type boardPageData struct {
	Board                   domain.RetroBoard
	CollectionProgress      app.CollectionProgress
	CollectionCardCount     int
	CollectionKudosCount    int
	TeamName                string
	Language                string
	Messages                []string
	SelectedTab             string
	EditEntryID             domain.ID
	EditActionItemID        domain.ID
	ActionItemDraft         actionItemDraft
	ActionItemError         string
	ActionItemMembers       []app.Member
	ActionItemMemberAvatars map[domain.ID]app.Member
	ActionItemToggleAllowed map[domain.ID]bool
	PreviousActionItems     []domain.ActionItem
	ShowActionItemsTab      bool
	ResultsHighlights       []resultsHighlight
	ResultsKudos            []kudosRecipientGroup
	CardGroups              map[domain.ID][]domain.Card
	ColumnItems             map[domain.ID][]boardColumnItem
	ColumnTitles            map[domain.ID]string
	CardRemaining           map[domain.ID]int
	KudosRemaining          int
	CardAvailable           bool
	KudosAvailable          bool
	CardDraft               string
	CardDraftColumn         domain.ID
	KudosDraft              string
	KudosRecipient          domain.ID
	KudosRecipientError     string
	KudosRecipientsNoted    map[domain.ID]bool
	KudosEditDrafts         map[domain.ID]kudosEditDraft
	CardEditDrafts          map[domain.ID]cardEditDraft
	OwnCards                []domain.Card
	OwnKudos                []domain.Kudos
	Members                 []app.Member
	KudosGroups             map[domain.ID][]kudosRecipientGroup
	FacilitatorName         string
	Facilitator             app.Member
	FacilitatorError        string
	CSRF                    string
	CanManage               bool
	CanManageTimer          bool
	CanReassignFacilitator  bool
	CanModerateEntries      bool
	ModerationMessage       string
	CanManageActionItems    bool
	CanAddCards             bool
	CanGroup                bool
	CanVote                 bool
	CanMarkVotingDone       bool
	VotingKeyChanged        bool
	VoteBudget              int
	VoteRemaining           map[domain.ID]int
	OwnVotes                map[app.VoteEntry]int
	OwnKudosVotes           map[domain.ID]bool
	KudosReactions          map[domain.ID]kudosReactionMessageView
	KudosVoteBudget         int
	KudosVoteUsed           int
	KudosVoteRemaining      int
	VotingDone              bool
	VotingDoneCount         int
	VotingParticipants      int
	VotingNotDone           []app.Member
	VotingNotDoneMore       int
	Timer                   retroTimerPageData
	CanManageTeam           bool
	UserID                  domain.ID
	UserName                string
	UserAvatar              app.Member
	OOB                     bool
}

type retroTimerPageData struct {
	Active          bool
	Running         bool
	Expired         bool
	Phase           domain.RetroPhase
	ThemeID         domain.ID
	EndAtMillis     int64
	RemainingMillis int64
	ServerNowMillis int64
	Display         string
}

type retroTimerControlsData struct {
	Data    boardPageData
	ThemeID domain.ID
}

type retroTimerActionData struct {
	Data     boardPageData
	Action   string
	LabelKey string
}

type teamActionItemsPageData struct {
	TeamName                string
	Language                string
	CSRF                    string
	Status                  string
	FilterTabs              linkTabListData
	Items                   []domain.ActionItem
	Groups                  []teamActionItemGroup
	Members                 map[domain.ID]app.Member
	ActionItemToggleAllowed map[domain.ID]bool
}

type linkTabListData struct {
	Label string
	Tabs  []linkTabData
}

type linkTabData struct {
	Label   string
	Href    string
	Count   int
	Current bool
}

type teamActionItemGroup struct {
	RetroID        domain.ID
	RetroTitle     string
	RetroCreatedAt time.Time
	Items          []domain.ActionItem
}

type actionItemDraft struct {
	Present          bool
	Body             string
	ResponsibleID    domain.ID
	BodyError        string
	ResponsibleError string
}

type actionItemToggleData struct {
	Language  string
	Item      domain.ActionItem
	CSRF      string
	CanToggle bool
	Source    string
	RetroID   domain.ID
	Status    string
}

type boardColumnItem struct {
	IsTheme  bool
	Card     domain.Card
	Theme    domain.Theme
	Position int
}

type boardCardTemplateData struct {
	Data         boardPageData
	Card         domain.Card
	ThemeID      domain.ID
	OwnVoteCount int
	Remaining    int
}

type boardThemeTemplateData struct {
	Data         boardPageData
	Theme        domain.Theme
	OwnVoteCount int
	Remaining    int
}

type voteControlsTemplateData struct {
	Data      boardPageData
	Kind      string
	ID        domain.ID
	Count     int
	Remaining int
}

type boardColumnTemplateData struct {
	Data       boardPageData
	Column     domain.RetroColumn
	ThemeCount int
}

type recipientSelectTemplateData struct {
	Data               boardPageData
	Selected           domain.ID
	FieldID            string
	Error              string
	AllowSelectedNoted bool
}

type kudosRecipientGroup struct {
	MemberID  domain.ID
	Name      string
	Color     string
	Count     int
	VoteCount int
	OwnVote   bool
	Items     []domain.Kudos
	Avatar    app.Member
}

type kudosReactionPillView struct {
	Kind      app.KudosReactionKind
	Emoji     string
	Count     int
	Own       bool
	CanToggle bool
	ShowCount bool
}

type kudosReactionPickerOption struct {
	Kind  app.KudosReactionKind
	Emoji string
	Own   bool
}

type kudosReactionMessageView struct {
	Pills  []kudosReactionPillView
	Picker []kudosReactionPickerOption
}

type kudosRecipientCardTemplateData struct {
	Data  boardPageData
	Group kudosRecipientGroup
}

type kudosEditDraft struct {
	Present        bool
	RecipientID    domain.ID
	Message        string
	RecipientError string
	MessageError   string
}

type cardEditDraft struct {
	Present bool
	Body    string
	Error   string
}

func pageLanguage(r *http.Request) string {
	return requestLanguage(r)
}

func (h *Handler) retrospectivesPage(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeMember(w, r)
	if !ok {
		return
	}
	participantName, participantAvatar := sess.Member.DisplayName, sess.Member
	retros, err := h.retros.List(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to handle request", err)
		return
	}
	var current *app.RetrospectiveListItem
	completed := make([]app.RetrospectiveListItem, 0, len(retros))
	for i := range retros {
		if retros[i].Retro.Phase == domain.PhaseResults {
			completed = append(completed, retros[i])
			continue
		}
		if current == nil {
			current = &retros[i]
		}
	}
	canManage := canManageTeam(&sess.Member)
	data := retrospectivesPageData{TeamName: sess.TeamName, CanManageTeam: canManage, Language: pageLanguage(r), Retros: completed, CurrentRetro: current, CSRF: sess.CSRF, UserAvatar: participantAvatar}
	data.UserName = participantName

	if current != nil {
		data.CurrentCardCount = current.CardCount
		data.CanDeleteCurrent = canManage && (current.Retro.Phase == domain.PhaseCollect || current.Retro.Phase == domain.PhaseGrouping) && current.VoteCount == 0 && current.ActionItemCount == 0
	}
	switch r.URL.Query().Get("notice") {
	case "retro-deleted":
		data.Notice = text(pageLanguage(r), "current_retro.deleted")
	case "retro-unfinished":
		data.Notice = text(pageLanguage(r), "error.unfinished_retro")
	case "admin-removed":
		data.Notice = text(pageLanguage(r), "status.admin_removed")
	}
	h.renderWithSession(r.Context(), w, "retrospectives.html", data, &sess)
}

func (h *Handler) newRetrospectivePage(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeMember(w, r)
	if !ok {
		return
	}
	afterID := domain.ID(r.URL.Query().Get("after"))
	retrospectives, err := h.retros.List(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to load retrospectives for title suggestion", err)
		return
	}
	for i := range retrospectives {
		if retrospectives[i].Retro.Phase == domain.PhaseResults {
			continue
		}
		h.setBoardFlash(w, r, retrospectives[i].Retro.ID, "unfinished-retro")
		http.Redirect(w, r, "/retrospectives/"+string(retrospectives[i].Retro.ID), http.StatusSeeOther) //nolint:gosec // ID comes from the team's retro list.
		return
	}
	data := retrospectivesPageData{TeamName: sess.TeamName, CanManageTeam: canManageTeam(&sess.Member), Language: pageLanguage(r), CSRF: sess.CSRF, New: true, AfterID: afterID}
	retroValues := make([]domain.Retrospective, 0, len(retrospectives))
	for i := range retrospectives {
		retroValues = append(retroValues, retrospectives[i].Retro)
	}
	data.TitleDraft = app.SuggestedRetroTitle(retroValues, text(pageLanguage(r), "retro.suggested_prefix"))
	if !canManageTeam(&sess.Member) {
		if afterID == "" {
			writeNotFound(w, r)
			return
		}
		board, boardErr := h.retros.Board(r.Context(), sess.TeamID, afterID)
		if boardErr != nil || board.Retro.Phase == domain.PhaseCollect || board.Retro.FacilitatorMemberID != sess.MemberID {
			writeNotFound(w, r)
			return
		}
		data.FacilitatorID = board.Retro.FacilitatorMemberID
		data.AfterColumns = board.Columns
		data.UserName, data.FacilitatorName = sess.Member.DisplayName, sess.Member.DisplayName
	} else {
		data.UserName = sess.Member.DisplayName
	}

	members, err := h.teams.ListMembers(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to load team members", err)
		return
	}
	data.Members = make([]app.Member, 0, len(members))
	for i := range members {
		member := &members[i]
		if member.ArchivedAt == nil {
			data.Members = append(data.Members, *member)
		}
	}
	if afterID != "" && canManageTeam(&sess.Member) {
		board, boardErr := h.retros.Board(r.Context(), sess.TeamID, afterID)
		if boardErr != nil {
			if errors.Is(boardErr, app.ErrNotFound) {
				writeNotFound(w, r)
			} else {
				internalError(w, r, "Failed to load source retrospective", boardErr)
			}
			return
		}
		data.AfterColumns = board.Columns
		data.FacilitatorID, data.FacilitatorName = board.Retro.FacilitatorMemberID, ""
		for i := range data.Members {
			member := &data.Members[i]
			if member.ID == data.FacilitatorID {
				data.FacilitatorName = member.DisplayName
			}
		}
	}
	h.renderWithSession(r.Context(), w, "retrospectives.html", data, &sess)
}

func (h *Handler) createRetrospective(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeAuthenticatedMemberPost(w, r)
	if !ok {
		return
	}
	title, valid := requireFormTextAllowEmpty(w, r, "title", maxRetroTitleRunes)
	if !valid {
		return
	}
	var facilitatorID, afterID domain.ID
	var sourceColumns []domain.RetroColumn
	rawAfterID, valid := optionalFormValue(w, r, "after")
	if !valid {
		return
	}
	if rawAfterID != "" {
		afterID, valid = requireFormID(w, r, "after")
		if !valid {
			return
		}
		board, boardErr := h.retros.Board(r.Context(), sess.TeamID, afterID)
		if boardErr != nil {
			if errors.Is(boardErr, app.ErrNotFound) {
				writeNotFound(w, r)
			} else {
				internalError(w, r, "Failed to load source retrospective", boardErr)
			}
			return
		}
		sourceColumns = board.Columns
		if !canManageTeam(&sess.Member) {
			if board.Retro.Phase == domain.PhaseCollect || board.Retro.FacilitatorMemberID != sess.MemberID {
				writeNotFound(w, r)
				return
			}
			facilitatorID = board.Retro.FacilitatorMemberID
		}
	}
	if canManageTeam(&sess.Member) {
		var valid bool
		facilitatorID, valid = requireFormID(w, r, "facilitator_member_id")
		if !valid {
			return
		}
	} else if afterID == "" {
		writeNotFound(w, r)
		return
	}
	var retro domain.Retrospective
	var err error
	if len(sourceColumns) == 0 {
		retro, err = h.retros.Create(r.Context(), sess.TeamID, title, facilitatorID)
	} else {
		retro, err = h.retros.CreateWithColumns(r.Context(), sess.TeamID, title, facilitatorID, sourceColumns)
	}
	if err != nil {
		titleError, facilitatorError := "", ""
		switch {
		case errors.Is(err, app.ErrInvalidRetroTitle):
			titleError = text(pageLanguage(r), "error.title_length")
		case errors.Is(err, app.ErrFacilitatorUnavailable):
			facilitatorError = text(pageLanguage(r), "error.facilitator_required")
		case errors.Is(err, app.ErrUnfinishedRetro):
			h.renderRetrospectivesConflict(w, r, &sess)
			return
		default:
			internalError(w, r, "Failed to create retrospective", err)
			return
		}
		members, listErr := h.teams.ListMembers(r.Context(), sess.TeamID)
		if listErr != nil {
			internalError(w, r, "Failed to load team members", listErr)
			return
		}
		active := members[:0]
		for i := range members {
			if members[i].ArchivedAt == nil {
				active = append(active, members[i])
			}
		}
		data := retrospectivesPageData{
			TeamName: sess.TeamName, CanManageTeam: canManageTeam(&sess.Member), Language: pageLanguage(r), UserName: sess.Member.DisplayName,
			New: true, TitleDraft: title, FacilitatorID: facilitatorID, AfterID: afterID,
			FacilitatorName: sess.Member.DisplayName, Members: active, AfterColumns: sourceColumns, CSRF: sess.CSRF,
			TitleError: titleError, FacilitatorError: facilitatorError,
		}
		h.renderStatusWithSession(r.Context(), w, "retrospectives.html", data, http.StatusBadRequest, &sess)
		return
	}
	http.Redirect(w, r, "/retrospectives/"+string(retro.ID), http.StatusSeeOther)
}

func (h *Handler) renderRetrospectivesConflict(w http.ResponseWriter, r *http.Request, sess *session) {
	retros, err := h.retros.List(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to render retrospective conflict", err)
		return
	}
	var current *app.RetrospectiveListItem
	for i := range retros {
		if retros[i].Retro.Phase != domain.PhaseResults {
			current = &retros[i]
			break
		}
	}
	data := retrospectivesPageData{
		TeamName: sess.TeamName, CanManageTeam: canManageTeam(&sess.Member), Language: pageLanguage(r),
		UserName: sess.Member.DisplayName, UserAvatar: sess.Member, Retros: retros, CurrentRetro: current,
		CSRF: sess.CSRF, Notice: text(pageLanguage(r), "error.unfinished_retro"),
	}
	if current != nil {
		data.CurrentCardCount = current.CardCount
	}
	h.renderStatusWithSession(r.Context(), w, "retrospectives.html", data, http.StatusConflict, sess)
}

func (h *Handler) deleteRetrospective(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeAuthenticatedMemberPost(w, r)
	if !ok {
		return
	}
	if !canManageTeam(&sess.Member) {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	if err := h.retros.Delete(r.Context(), sess.TeamID, retroID); err != nil {
		switch {
		case errors.Is(err, app.ErrNotFound):
			writeNotFound(w, r)
		case errors.Is(err, app.ErrRetroDeletionUnavailable):
			http.Error(w, text(pageLanguage(r), "error.retro_delete_phase"), http.StatusConflict)
		case errors.Is(err, app.ErrRetroHasVotes):
			http.Error(w, text(pageLanguage(r), "error.retro_delete_votes"), http.StatusConflict)
		case errors.Is(err, app.ErrRetroHasActionItems):
			http.Error(w, text(pageLanguage(r), "error.retro_delete_action_items"), http.StatusConflict)
		default:
			internalError(w, r, "Failed to delete retrospective", err)
		}
		return
	}
	h.events.PublishRetroDeleted(r.Context(), retroID)
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", "/retrospectives?notice=retro-deleted")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, "/retrospectives?notice=retro-deleted", http.StatusSeeOther)
}

func (h *Handler) revealRetrospective(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoardPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if errors.Is(err, app.ErrNotFound) {
		writeNotFound(w, r)
		return
	}
	if err != nil {
		internalError(w, r, "Failed to load retrospective before reveal", err)
		return
	}
	if !canFacilitate(&sess.Member, &board.Retro) {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return
	}
	if err := h.retros.Reveal(r.Context(), sess.TeamID, retroID); err != nil {
		writeNotFound(w, r)
		return
	}
	if !refreshAfterHTMX(w, r) {
		http.Redirect(w, r, "/retrospectives/"+string(retroID), http.StatusSeeOther) //nolint:gosec // Редирект остаётся внутри сервиса и строится из ID маршрута.
	}
}

func (h *Handler) startRetroTimer(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoardPost(w, r)
	if !ok {
		return
	}
	minutes, valid := parseFormInt(w, r, "minutes")
	if !valid {
		return
	}
	if err := h.retros.StartTimer(r.Context(), sess.TeamID, domain.ID(r.PathValue("id")), sess.MemberID, domain.ID(r.FormValue("theme_id")), time.Duration(minutes)*time.Minute); err != nil {
		retroTimerMutationError(w, r, err)
		return
	}
	respondToGroupingMutation(w, r, domain.ID(r.PathValue("id")))
}

func (h *Handler) pauseRetroTimer(w http.ResponseWriter, r *http.Request) {
	h.mutateRetroTimer(w, r, h.retros.PauseTimer)
}

func (h *Handler) resumeRetroTimer(w http.ResponseWriter, r *http.Request) {
	h.mutateRetroTimer(w, r, h.retros.ResumeTimer)
}

func (h *Handler) addRetroTimerMinute(w http.ResponseWriter, r *http.Request) {
	h.mutateRetroTimer(w, r, h.retros.AddTimerMinute)
}

func (h *Handler) stopRetroTimer(w http.ResponseWriter, r *http.Request) {
	h.mutateRetroTimer(w, r, h.retros.StopTimer)
}

func (h *Handler) mutateRetroTimer(w http.ResponseWriter, r *http.Request, mutate func(context.Context, domain.ID, domain.ID, domain.ID) error) {
	sess, ok := h.authorizeBoardPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	if err := mutate(r.Context(), sess.TeamID, retroID, sess.MemberID); err != nil {
		retroTimerMutationError(w, r, err)
		return
	}
	respondToGroupingMutation(w, r, retroID)
}

func retroTimerMutationError(w http.ResponseWriter, r *http.Request, cause error) {
	switch {
	case errors.Is(cause, app.ErrNotFound):
		writeNotFound(w, r)
	case errors.Is(cause, app.ErrTimerForbidden):
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
	case errors.Is(cause, app.ErrTimerUnavailable):
		http.Error(w, text(pageLanguage(r), "error.timer_unavailable"), http.StatusConflict)
	case errors.Is(cause, app.ErrInvalidTimerDuration):
		http.Error(w, text(pageLanguage(r), "error.timer_duration"), http.StatusBadRequest)
	default:
		internalError(w, r, "Failed to update retrospective timer", cause)
	}
}

func (h *Handler) startVoting(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoardPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if errors.Is(err, app.ErrNotFound) {
		writeNotFound(w, r)
		return
	}
	if err != nil {
		internalError(w, r, "Failed to load retrospective before voting start", err)
		return
	}
	if !canFacilitate(&sess.Member, &board.Retro) {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return
	}
	budget, valid := parseFormInt(w, r, "budget")
	if !valid {
		h.votingMutationError(w, r, retroID, app.ErrInvalidVoteBudget)
		return
	}
	if err := h.retros.StartVoting(r.Context(), sess.TeamID, retroID, budget); err != nil {
		h.votingMutationError(w, r, retroID, err)
		return
	}
	respondToGroupingMutation(w, r, retroID)
}

func (h *Handler) finishVoting(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoardPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if errors.Is(err, app.ErrNotFound) {
		writeNotFound(w, r)
		return
	}
	if err != nil {
		internalError(w, r, "Failed to load retrospective before voting completion", err)
		return
	}
	if !canFacilitate(&sess.Member, &board.Retro) {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return
	}
	if err := h.retros.FinishVoting(r.Context(), sess.TeamID, retroID); err != nil {
		h.votingMutationError(w, r, retroID, err)
		return
	}
	respondToGroupingMutation(w, r, retroID)
}

func (h *Handler) loadActionItemBoard(w http.ResponseWriter, r *http.Request, sess *session) (domain.RetroBoard, bool) {
	retroID := domain.ID(r.PathValue("id"))
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if errors.Is(err, app.ErrNotFound) {
		writeNotFound(w, r)
		return domain.RetroBoard{}, false
	}
	if err != nil {
		internalError(w, r, "Failed to load retrospective for action items", err)
		return domain.RetroBoard{}, false
	}
	if !canFacilitate(&sess.Member, &board.Retro) {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return domain.RetroBoard{}, false
	}
	return board, true
}

func (h *Handler) addActionItem(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoardPost(w, r)
	if !ok {
		return
	}
	if _, ok := h.loadActionItemBoard(w, r, &sess); !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	responsibleID, valid := requireOptionalFormID(w, r, "responsible_member_id")
	if !valid {
		return
	}
	body, valid := requireFormTextAllowEmpty(w, r, "body", maxActionItemRunes)
	if !valid {
		return
	}
	_, err := h.retros.AddActionItem(r.Context(), sess.TeamID, retroID, body, responsibleID)
	if err != nil {
		h.actionItemMutationError(w, r, &sess, retroID, "", body, responsibleID, err)
		return
	}
	respondToGroupingMutation(w, r, retroID)
}

func (h *Handler) openActionItemEdit(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoardPost(w, r)
	if !ok {
		return
	}
	board, ok := h.loadActionItemBoard(w, r, &sess)
	if !ok {
		return
	}
	itemID, valid := requireFormID(w, r, "action_item_id")
	if !valid {
		return
	}
	var selected *domain.ActionItem
	for index := range board.ActionItems {
		if board.ActionItems[index].ID == itemID {
			selected = &board.ActionItems[index]
			break
		}
	}
	if selected == nil {
		writeNotFound(w, r)
		return
	}
	if board.Retro.Phase != domain.PhaseDiscussion {
		http.Error(w, text(pageLanguage(r), "error.discussion_finished"), http.StatusConflict)
		return
	}
	data, err := h.boardData(r, &sess, &board, nil)
	if err != nil {
		internalError(w, r, "Failed to render action item edit form", err)
		return
	}
	data.EditActionItemID = itemID
	data.SelectedTab = "action-items"
	data.ActionItemDraft = actionItemDraft{Present: true, Body: selected.Body, ResponsibleID: selected.ResponsibleMemberID}
	h.renderWithSession(r.Context(), w, "retro_board.html", data, &sess)
}

func (h *Handler) updateActionItem(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoardPost(w, r)
	if !ok {
		return
	}
	board, ok := h.loadActionItemBoard(w, r, &sess)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	itemID, valid := requireFormID(w, r, "action_item_id")
	if !valid {
		return
	}
	if !boardHasActionItem(&board, itemID) {
		writeNotFound(w, r)
		return
	}
	body, valid := requireFormTextAllowEmpty(w, r, "body", maxActionItemRunes)
	if !valid {
		return
	}
	responsibleID, valid := requireOptionalFormID(w, r, "responsible_member_id")
	if !valid {
		return
	}
	if err := h.retros.UpdateActionItem(r.Context(), sess.TeamID, retroID, itemID, body, responsibleID); err != nil {
		h.actionItemMutationError(w, r, &sess, retroID, itemID, body, responsibleID, err)
		return
	}
	respondToGroupingMutation(w, r, retroID)
}

func (h *Handler) deleteActionItem(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoardPost(w, r)
	if !ok {
		return
	}
	board, ok := h.loadActionItemBoard(w, r, &sess)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	itemID, valid := requireFormID(w, r, "action_item_id")
	if !valid {
		return
	}
	if !boardHasActionItem(&board, itemID) {
		writeNotFound(w, r)
		return
	}
	if err := h.retros.DeleteActionItem(r.Context(), sess.TeamID, retroID, itemID); err != nil {
		h.actionItemMutationError(w, r, &sess, retroID, itemID, "", "", err)
		return
	}
	respondToGroupingMutation(w, r, retroID)
}

func boardHasActionItem(board *domain.RetroBoard, itemID domain.ID) bool {
	for i := range board.ActionItems {
		if board.ActionItems[i].ID == itemID {
			return true
		}
	}
	return false
}

func (h *Handler) deleteModeratedEntry(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoardPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if errors.Is(err, app.ErrNotFound) {
		writeNotFound(w, r)
		return
	}
	if err != nil {
		internalError(w, r, "Failed to load retrospective before moderation deletion", err)
		return
	}
	if !canFacilitate(&sess.Member, &board.Retro) {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return
	}
	kindValue, valid := requireFormEnum(w, r, "entry_type", string(app.ModeratedCard), string(app.ModeratedKudos))
	if !valid {
		return
	}
	kind := app.ModeratedEntryKind(kindValue)
	entryID, valid := requireFormID(w, r, "entry_id")
	if !valid {
		return
	}
	if kind != app.ModeratedCard && kind != app.ModeratedKudos {
		writeFormError(w, r)
		return
	}
	if err := h.retros.DeleteModeratedEntry(r.Context(), sess.TeamID, retroID, entryID, kind); err != nil {
		switch {
		case errors.Is(err, app.ErrModeratedEntryNotFound):
			writeNotFound(w, r)
		case errors.Is(err, app.ErrModeratedEntryUnavailable):
			h.renderModeratedEntryMessage(w, r, &sess, retroID, text(pageLanguage(r), "error.reveal_required"), http.StatusConflict)
		default:
			internalError(w, r, "Failed to delete moderated retrospective entry", err)
		}
		return
	}
	slog.InfoContext(r.Context(), "Moderated retrospective entry deleted",
		"retro_id", retroID, "entry_type", kind, "entry_id", entryID, "member_id", sess.MemberID)
	respondToGroupingMutation(w, r, retroID)
}

func (h *Handler) reassignFacilitator(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoardPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if errors.Is(err, app.ErrNotFound) {
		writeNotFound(w, r)
		return
	}
	if err != nil {
		internalError(w, r, "Failed to load retrospective before facilitator reassignment", err)
		return
	}
	if !canFacilitate(&sess.Member, &board.Retro) {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return
	}
	newFacilitatorID, valid := requireFormID(w, r, "facilitator_member_id")
	if !valid {
		return
	}
	previousFacilitatorID, changed, err := h.retros.ReassignFacilitator(r.Context(), sess.TeamID, retroID, newFacilitatorID)
	if err != nil {
		switch {
		case errors.Is(err, app.ErrNotFound):
			writeNotFound(w, r)
		case errors.Is(err, app.ErrRetroResults):
			h.renderFacilitatorReassignmentError(w, r, &sess, retroID, text(pageLanguage(r), "error.retro_results"), http.StatusConflict)
		case errors.Is(err, app.ErrFacilitatorUnavailable):
			h.renderFacilitatorReassignmentError(w, r, &sess, retroID, text(pageLanguage(r), "error.active_member_required"), http.StatusBadRequest)
		default:
			internalError(w, r, "Failed to reassign retrospective facilitator", err)
		}
		return
	}
	if changed {
		slog.InfoContext(r.Context(), "Retrospective facilitator reassigned",
			"retro_id", retroID,
			"changed_by_member_id", sess.MemberID,
			"previous_facilitator_member_id", previousFacilitatorID,
			"new_facilitator_member_id", newFacilitatorID,
		)
	}
	respondToGroupingMutation(w, r, retroID)
}

func (h *Handler) renderFacilitatorReassignmentError(w http.ResponseWriter, r *http.Request, sess *session, retroID domain.ID, message string, status int) {
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if err != nil {
		if errors.Is(err, app.ErrNotFound) {
			writeNotFound(w, r)
			return
		}
		internalError(w, r, "Failed to refresh board after facilitator reassignment was rejected", err)
		return
	}
	votingKeyChanged, err := h.recordVotingBoardOpen(r, sess, &board)
	if err != nil {
		internalError(w, r, "Failed to refresh voting state after facilitator reassignment was rejected", err)
		return
	}
	data, err := h.boardData(r, sess, &board, &votingKeyChanged)
	if err != nil {
		internalError(w, r, "Failed to render board after facilitator reassignment was rejected", err)
		return
	}
	data.OOB = true
	data.FacilitatorError = message
	h.renderStatus(r.Context(), w, "retro_board_fragment.html", data, status)
}

func (h *Handler) renderModeratedEntryMessage(w http.ResponseWriter, r *http.Request, sess *session, retroID domain.ID, message string, status int) {
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if err != nil {
		if errors.Is(err, app.ErrNotFound) {
			writeNotFound(w, r)
			return
		}
		internalError(w, r, "Failed to refresh board after moderation deletion", err)
		return
	}
	votingKeyChanged, err := h.recordVotingBoardOpen(r, sess, &board)
	if err != nil {
		internalError(w, r, "Failed to refresh voting state after moderation deletion", err)
		return
	}
	data, err := h.boardData(r, sess, &board, &votingKeyChanged)
	if err != nil {
		internalError(w, r, "Failed to render board after moderation deletion", err)
		return
	}
	data.OOB = true
	data.ModerationMessage = message
	h.renderStatus(r.Context(), w, "retro_board_fragment.html", data, status)
}

func (h *Handler) actionItemMutationError(w http.ResponseWriter, r *http.Request, sess *session, retroID, itemID domain.ID, body string, responsibleID domain.ID, cause error) {
	if errors.Is(cause, app.ErrNotFound) {
		writeNotFound(w, r)
		return
	}
	if errors.Is(cause, app.ErrActionItemNotFound) {
		writeNotFound(w, r)
		return
	}
	if !errors.Is(cause, app.ErrInvalidActionItem) &&
		!errors.Is(cause, app.ErrActionItemLimitReached) &&
		!errors.Is(cause, app.ErrActionItemResponsibleUnavailable) &&
		!errors.Is(cause, app.ErrActionItemDiscussionUnavailable) {
		internalError(w, r, "Failed to change retrospective action item", cause)
		return
	}
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if err != nil {
		internalError(w, r, "Failed to reload board after invalid action item", err)
		return
	}
	data, err := h.boardData(r, sess, &board, nil)
	if err != nil {
		internalError(w, r, "Failed to render board after invalid action item", err)
		return
	}
	data.EditActionItemID = itemID
	data.ActionItemDraft = actionItemDraft{Present: true, Body: body, ResponsibleID: responsibleID}
	switch {
	case errors.Is(cause, app.ErrInvalidActionItem):
		data.ActionItemDraft.BodyError = text(pageLanguage(r), "error.action_item_text")
	case errors.Is(cause, app.ErrActionItemLimitReached):
		data.ActionItemDraft.BodyError = text(pageLanguage(r), "error.action_item_limit")
	case errors.Is(cause, app.ErrActionItemResponsibleUnavailable):
		data.ActionItemDraft.ResponsibleError = text(pageLanguage(r), "error.action_item_owner")
	case errors.Is(cause, app.ErrActionItemNotFound):
		data.ActionItemError = text(pageLanguage(r), "error.action_item_unavailable")
	case errors.Is(cause, app.ErrActionItemDiscussionUnavailable):
		data.ActionItemError = text(pageLanguage(r), "error.discussion_finished")
	}
	status := http.StatusBadRequest
	if errors.Is(cause, app.ErrActionItemLimitReached) || errors.Is(cause, app.ErrActionItemDiscussionUnavailable) {
		status = http.StatusConflict
	}
	if r.Header.Get("HX-Request") == "true" {
		data.OOB = true
		h.renderStatus(r.Context(), w, "retro_board_fragment.html", data, status)
		return
	}
	h.renderStatusWithSession(r.Context(), w, "retro_board.html", data, status, sess)
}

func (h *Handler) finishDiscussion(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoardPost(w, r)
	if !ok {
		return
	}
	if _, ok := h.loadActionItemBoard(w, r, &sess); !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	if err := h.retros.FinishDiscussion(r.Context(), sess.TeamID, retroID); err != nil {
		switch {
		case errors.Is(err, app.ErrDiscussionUnavailable):
			http.Error(w, text(pageLanguage(r), "error.discussion_finished"), http.StatusConflict)
		case errors.Is(err, app.ErrNotFound):
			writeNotFound(w, r)
		default:
			internalError(w, r, "Failed to finish retrospective discussion", err)
		}
		return
	}
	respondToGroupingMutation(w, r, retroID)
}

func (h *Handler) changeVote(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeVotingPost(w, r)
	if !ok {
		return
	}
	kindValue, valid := requireFormEnum(w, r, "kind", string(app.VoteCard), string(app.VoteTheme), string(app.VoteRecipient))
	if !valid {
		return
	}
	kind := app.VoteEntryKind(kindValue)
	entryID, valid := requireFormID(w, r, "entry_id")
	if !valid {
		return
	}
	add := strings.HasSuffix(r.URL.Path, "/add")
	retroID := domain.ID(r.PathValue("id"))
	err := h.retros.Vote(r.Context(), *sess.PersonalKey, sess.TeamID, retroID, sess.MemberID,
		app.VoteEntry{Kind: kind, ID: entryID}, add)
	if err != nil {
		h.votingMutationError(w, r, retroID, err)
		return
	}
	respondToGroupingMutation(w, r, retroID)
}

func (h *Handler) changeKudosReaction(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeMemberPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	kudosID, valid := requireFormID(w, r, "kudos_id")
	if !valid {
		return
	}
	kindValue, valid := requireFormEnum(w, r, "kind", string(app.KudosReactionClap), string(app.KudosReactionHeart), string(app.KudosReactionFire), string(app.KudosReactionLaugh))
	if !valid {
		return
	}
	kind := app.KudosReactionKind(kindValue)
	add := strings.HasSuffix(r.URL.Path, "/add")
	phase, err := h.retros.ChangeKudosReaction(r.Context(), *sess.PersonalKey, sess.TeamID, retroID, sess.MemberID, kudosID, kind, add)
	if err != nil {
		h.kudosReactionMutationError(w, r, &sess, retroID, kudosID, err)
		return
	}
	if r.Header.Get("HX-Request") == "true" {
		if phase == domain.PhaseVoting {
			w.Header().Set("HX-Trigger", "kudos-reaction-changed")
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	//nolint:gosec // Редирект остаётся внутри текущего ретро и ведёт на вкладку Kudos.
	http.Redirect(w, r, "/retrospectives/"+string(retroID)+"#tab-kudos", http.StatusSeeOther)
}

func (h *Handler) kudosReactionMutationError(w http.ResponseWriter, r *http.Request, sess *session, retroID, kudosID domain.ID, cause error) {
	if errors.Is(cause, app.ErrInvalidKudosReaction) {
		writeFormError(w, r)
		return
	}
	if errors.Is(cause, app.ErrKudosReactionUnavailable) {
		board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
		if err != nil {
			if errors.Is(err, app.ErrNotFound) {
				writeNotFound(w, r)
				return
			}
			internalError(w, r, "Failed to check kudos reaction target", err)
			return
		}
		for i := range board.Kudos {
			if board.Kudos[i].ID == kudosID {
				const status, messageKey = http.StatusConflict, "reaction-unavailable"
				if h.refreshAfterDeleteError(w, r, retroID, status, messageKey) {
					return
				}
				http.Error(w, text(pageLanguage(r), "error.reaction_unavailable"), status)
				return
			}
		}
		writeNotFound(w, r)
		return
	}
	internalError(w, r, "Failed to update kudos reaction", cause)
}

func (h *Handler) setVotingDone(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeVotingPost(w, r)
	if !ok {
		return
	}
	done := strings.HasSuffix(r.URL.Path, "/done")
	retroID := domain.ID(r.PathValue("id"))
	if err := h.retros.SetVotingDone(r.Context(), sess.TeamID, retroID, sess.MemberID, done); err != nil {
		h.votingMutationError(w, r, retroID, err)
		return
	}
	respondToGroupingMutation(w, r, retroID)
}

func (h *Handler) authorizeVotingPost(w http.ResponseWriter, r *http.Request) (session, bool) {
	sess, ok := h.authorizeBoard(w, r)
	if !ok {
		return session{}, false
	}
	if sess.MemberID == "" {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return session{}, false
	}
	if err := r.ParseForm(); err != nil {
		writeFormError(w, r)
		return session{}, false
	}
	if !validFormCSRF(r, sess.CSRF) {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return session{}, false
	}
	return sess, true
}

func (h *Handler) votingMutationError(w http.ResponseWriter, r *http.Request, retroID domain.ID, cause error) {
	status, key := http.StatusNotFound, "vote-unavailable"
	switch {
	case errors.Is(cause, app.ErrPersonalKeyChanged):
		status, key = http.StatusConflict, "personal-key-changed"
	case errors.Is(cause, app.ErrVotingBoardNotOpened):
		status, key = http.StatusConflict, "voting-board-not-opened"
	case errors.Is(cause, app.ErrVoteBudgetExceeded):
		status, key = http.StatusConflict, "vote-budget"
	case errors.Is(cause, app.ErrInvalidVoteBudget):
		http.Error(w, text(pageLanguage(r), "error.vote_budget"), http.StatusBadRequest)
		return
	case errors.Is(cause, app.ErrNotFound), errors.Is(cause, app.ErrVotingUnavailable):
	default:
		internalError(w, r, "Failed to update retrospective voting", cause)
		return
	}
	if r.Header.Get("HX-Request") == "true" {
		h.refreshAfterDeleteError(w, r, retroID, status, key)
		return
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure зависит от TLS; HttpOnly и SameSite установлены явно.
		Name: boardFlashCookieName, Value: key, Path: "/retrospectives/" + string(retroID), MaxAge: 60,
		HttpOnly: true, Secure: h.secureCookie || r.TLS != nil, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/retrospectives/"+string(retroID), http.StatusSeeOther) //nolint:gosec // Редирект строится из ID маршрута.
}

func (h *Handler) retroBoard(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoard(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if err != nil {
		writeNotFound(w, r)
		return
	}
	votingKeyChanged, err := h.recordVotingBoardOpen(r, &sess, &board)
	if err != nil {
		internalError(w, r, "Failed to record voting board open", err)
		return
	}
	data, err := h.boardData(r, &sess, &board, &votingKeyChanged)
	if err != nil {
		internalError(w, r, "Failed to handle request", err)
		return
	}
	if flash := h.consumeBoardFlash(w, r, retroID); flash != "" {
		data.Messages = []string{flash}
	}
	h.renderBoard(r.Context(), w, &data, &sess)
}

func (h *Handler) addRetroCard(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeMemberPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	columnID, valid := requireFormID(w, r, "column_id")
	if !valid {
		return
	}
	if err := h.retros.AuthorizeTeam(r.Context(), sess.TeamID, retroID); err != nil {
		writeNotFound(w, r)
		return
	}
	body, valid := requireFormTextAllowEmpty(w, r, "body", maxCardTextRunes)
	if !valid {
		return
	}
	card, err := h.retros.AddCard(r.Context(), *sess.PersonalKey, sess.MemberID, retroID, columnID, body)
	if err != nil {
		if h.renderQuotaError(w, r, &sess, retroID, err, body, columnID, "", "") {
			return
		}
		entryCreationError(w, r, err)
		return
	}
	http.Redirect(w, r, boardMutationLocation(retroID, string(card.ColumnID)), http.StatusSeeOther) //nolint:gosec // Редирект остаётся внутри сервиса и строится из ID маршрута.
}

func (h *Handler) addRetroKudos(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeMemberPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	columnID, valid := requireFormID(w, r, "column_id")
	if !valid {
		return
	}
	message, valid := requireFormTextAllowEmpty(w, r, "message", maxKudosTextRunes)
	if !valid {
		return
	}
	rawRecipientID, valid := optionalFormValue(w, r, "recipient_member_id")
	if !valid {
		return
	}
	if rawRecipientID == "" {
		board, boardErr := h.retros.Board(r.Context(), sess.TeamID, retroID)
		if boardErr != nil {
			writeNotFound(w, r)
			return
		}
		data, dataErr := h.boardData(r, &sess, &board, nil)
		if dataErr != nil {
			internalError(w, r, "Failed to render board after invalid kudos recipient", dataErr)
			return
		}
		data.KudosDraft = message
		data.KudosRecipientError = text(pageLanguage(r), "kudos.choose_recipient")
		selectKudosTab(&data)
		h.renderStatusWithSession(r.Context(), w, "retro_board.html", data, http.StatusBadRequest, &sess)
		return
	}
	recipientID, valid := requireFormID(w, r, "recipient_member_id")
	if !valid {
		return
	}
	kudos, err := h.retros.AddKudos(r.Context(), *sess.PersonalKey, sess.MemberID, retroID, columnID, recipientID, message)
	if err != nil {
		if h.renderQuotaError(w, r, &sess, retroID, err, "", "", message, recipientID) {
			return
		}
		entryCreationError(w, r, err)
		return
	}
	//nolint:gosec // Цель строится из проверенного ID ретро и фиксированного ключа вкладки.
	http.Redirect(w, r, boardMutationLocation(retroID, boardTabKey(domain.RetroColumn{ID: kudos.ColumnID, Kind: domain.ColumnKudos})), http.StatusSeeOther)
}

func (h *Handler) renderQuotaError(w http.ResponseWriter, r *http.Request, sess *session, retroID domain.ID, cause error, cardDraft string, cardColumn domain.ID, kudosDraft string, kudosRecipient domain.ID) bool {
	status := http.StatusConflict
	var message string
	switch {
	case errors.Is(cause, app.ErrCreationRate):
		status = http.StatusTooManyRequests
		message = text(pageLanguage(r), "error.kudos_rate_limit")
	case errors.Is(cause, app.ErrEntryLimit):
		message = text(pageLanguage(r), "error.card_limit")
	case errors.Is(cause, app.ErrRetroCapacity):
		message = text(pageLanguage(r), "error.retro_entry_limit")
	case errors.Is(cause, app.ErrKudosRecipientAlreadyNoted):
		message = text(pageLanguage(r), "error.kudos_duplicate")
	case errors.Is(cause, app.ErrEmptyText):
		status = http.StatusBadRequest
		message = text(pageLanguage(r), "error.kudos_empty")
	default:
		return false
	}
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if err != nil {
		internalError(w, r, "Failed to reload board after entry limit", err)
		return true
	}
	data, err := h.boardData(r, sess, &board, nil)
	if err != nil {
		internalError(w, r, "Failed to render board after entry limit", err)
		return true
	}
	data.Messages = []string{message}
	data.CardDraft, data.CardDraftColumn = cardDraft, cardColumn
	data.KudosDraft, data.KudosRecipient = kudosDraft, kudosRecipient
	if errors.Is(cause, app.ErrKudosRecipientAlreadyNoted) {
		data.KudosRecipientError = text(pageLanguage(r), "error.kudos_duplicate_other")
	}
	if cardColumn != "" {
		selectBoardTabByColumnID(&data, cardColumn)
	} else if kudosDraft != "" || kudosRecipient != "" {
		selectKudosTab(&data)
	}
	h.renderStatusWithSession(r.Context(), w, "retro_board.html", data, status, sess)
	return true
}

func boardMutationLocation(retroID domain.ID, tabKey string) string {
	return "/retrospectives/" + string(retroID) + "#tab-" + tabKey
}

func redirectAfterHTMX(w http.ResponseWriter, r *http.Request, location string) {
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", location)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	//nolint:gosec // location формируется приложением из ID ретро и вкладки, а не из пользовательского URL.
	http.Redirect(w, r, location, http.StatusSeeOther)
}

func refreshAfterHTMX(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("HX-Request") != "true" {
		return false
	}
	w.Header().Set("HX-Refresh", "true")
	w.WriteHeader(http.StatusNoContent)
	return true
}

func (h *Handler) refreshAfterDeleteError(w http.ResponseWriter, r *http.Request, retroID domain.ID, status int, messageKey string) bool {
	if r.Header.Get("HX-Request") != "true" {
		return false
	}
	//nolint:gosec // Flash-cookie ограничена доской и защищена HttpOnly, SameSite и Secure.
	http.SetCookie(w, &http.Cookie{
		Name: boardFlashCookieName, Value: messageKey,
		Path: "/retrospectives/" + string(retroID), MaxAge: 60,
		HttpOnly: true, Secure: h.secureCookie || r.TLS != nil, SameSite: http.SameSiteLaxMode,
	})
	w.Header().Set("HX-Refresh", "true")
	w.WriteHeader(status)
	return true
}

func (h *Handler) setBoardFlash(w http.ResponseWriter, r *http.Request, retroID domain.ID, messageKey string) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Flash-cookie ограничена доской и защищена HttpOnly, SameSite и Secure.
		Name: boardFlashCookieName, Value: messageKey, Path: "/retrospectives/" + string(retroID), MaxAge: 60,
		HttpOnly: true, Secure: h.secureCookie || r.TLS != nil, SameSite: http.SameSiteLaxMode,
	})
}

func (h *Handler) consumeBoardFlash(w http.ResponseWriter, r *http.Request, retroID domain.ID) string {
	cookie, err := r.Cookie(boardFlashCookieName)
	if err != nil {
		return ""
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure зависит от TLS; HttpOnly и SameSite установлены явно.
		Name: boardFlashCookieName, Value: "", Path: "/retrospectives/" + string(retroID),
		MaxAge: -1, HttpOnly: true, Secure: h.secureCookie || r.TLS != nil, SameSite: http.SameSiteLaxMode,
	})
	switch cookie.Value {
	case "unfinished-retro":
		return text(pageLanguage(r), "error.unfinished_retro")
	case "entry-not-found":
		return text(pageLanguage(r), "error.entry_unavailable")
	case "entry-conflict":
		return text(pageLanguage(r), "error.entry_conflict")
	case "vote-budget":
		return text(pageLanguage(r), "error.vote_limit")
	case "vote-invalid-budget":
		return text(pageLanguage(r), "error.vote_budget")
	case "vote-unavailable":
		return text(pageLanguage(r), "error.vote_unavailable")
	case "voting-board-not-opened":
		return text(pageLanguage(r), "error.refresh_board")
	case "personal-key-changed":
		return text(pageLanguage(r), "common.password_changed_message")
	case "reaction-unavailable":
		return text(pageLanguage(r), "error.reaction_unavailable")
	default:
		return ""
	}
}

func (h *Handler) refreshAfterDeleteFailure(w http.ResponseWriter, r *http.Request, retroID domain.ID, err error) bool {
	status, messageKey := http.StatusNotFound, "entry-not-found"
	switch {
	case errors.Is(err, app.ErrNotFound):
	case errors.Is(err, app.ErrInvalidCard), errors.Is(err, app.ErrInvalidRetro):
		status = http.StatusBadRequest
	case errors.Is(err, app.ErrKudosRecipientAlreadyNoted):
		status, messageKey = http.StatusConflict, "entry-conflict"
	default:
		return false
	}
	return h.refreshAfterDeleteError(w, r, retroID, status, messageKey)
}

func selectBoardTabByColumnID(data *boardPageData, columnID domain.ID) {
	for _, column := range data.Board.Columns {
		if column.ID == columnID {
			data.SelectedTab = boardTabKey(column)
			return
		}
	}
}

func selectKudosTab(data *boardPageData) {
	for _, column := range data.Board.Columns {
		if column.Kind == domain.ColumnKudos {
			data.SelectedTab = boardTabKey(column)
			return
		}
	}
}

func entryCreationError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, app.ErrNotFound) {
		writeNotFound(w, r)
		return
	}
	if errors.Is(err, app.ErrInvalidCard) || errors.Is(err, app.ErrInvalidKudos) || errors.Is(err, app.ErrInvalidRetro) || errors.Is(err, app.ErrEmptyText) {
		writeFormError(w, r)
		return
	}
	internalError(w, r, "Failed to create retrospective entry", err)
}

func entryMutationError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, app.ErrNotFound) {
		writeNotFound(w, r)
		return
	}
	if errors.Is(err, app.ErrInvalidCard) || errors.Is(err, app.ErrInvalidKudos) || errors.Is(err, app.ErrInvalidRetro) || errors.Is(err, app.ErrEmptyText) {
		writeFormError(w, r)
		return
	}
	internalError(w, r, "Failed to update or delete retrospective entry", err)
}

func (h *Handler) ownedCardColumn(r *http.Request, sess *session, retroID, cardID domain.ID) (domain.ID, error) {
	cards, err := h.retros.OwnCards(r.Context(), *sess.PersonalKey, sess.TeamID, retroID, sess.MemberID)
	if err != nil {
		return "", err
	}
	for _, card := range cards {
		if card.ID == cardID {
			return card.ColumnID, nil
		}
	}
	return "", app.ErrNotFound
}

func (h *Handler) ownedKudosColumn(r *http.Request, sess *session, retroID, kudosID domain.ID) (domain.ID, error) {
	items, err := h.retros.OwnKudos(r.Context(), *sess.PersonalKey, sess.TeamID, retroID, sess.MemberID)
	if err != nil {
		return "", err
	}
	for index := range items {
		kudos := &items[index]
		if kudos.ID == kudosID {
			return kudos.ColumnID, nil
		}
	}
	return "", app.ErrNotFound
}

func ownedEntryLookupError(w http.ResponseWriter, r *http.Request, message string, err error) {
	if errors.Is(err, app.ErrNotFound) {
		writeNotFound(w, r)
		return
	}
	internalError(w, r, message, err)
}

func (h *Handler) openRetroCardEdit(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeMemberPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	cardID, valid := requireFormID(w, r, "entry_id")
	if !valid {
		return
	}
	columnID, err := h.ownedCardColumn(r, &sess, retroID, cardID)
	if err != nil {
		ownedEntryLookupError(w, r, "Failed to find owned card", err)
		return
	}
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if err != nil {
		internalError(w, r, "Failed to load board for card editing", err)
		return
	}
	data, err := h.boardData(r, &sess, &board, nil)
	if err != nil {
		internalError(w, r, "Failed to render board for card editing", err)
		return
	}
	data.EditEntryID = cardID
	selectBoardTabByColumnID(&data, columnID)
	h.renderWithSession(r.Context(), w, "retro_board.html", data, &sess)
}

func (h *Handler) openRetroKudosEdit(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeMemberPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	kudosID, valid := requireFormID(w, r, "entry_id")
	if !valid {
		return
	}
	if _, err := h.ownedKudosColumn(r, &sess, retroID, kudosID); err != nil {
		ownedEntryLookupError(w, r, "Failed to find owned kudos", err)
		return
	}
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if err != nil {
		internalError(w, r, "Failed to load board for kudos editing", err)
		return
	}
	data, err := h.boardData(r, &sess, &board, nil)
	if err != nil {
		internalError(w, r, "Failed to render board for kudos editing", err)
		return
	}
	data.EditEntryID = kudosID
	selectKudosTab(&data)
	h.renderWithSession(r.Context(), w, "retro_board.html", data, &sess)
}

func (h *Handler) editRetroKudos(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeMemberPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	kudosID, valid := requireFormID(w, r, "entry_id")
	if !valid {
		return
	}
	columnID, err := h.ownedKudosColumn(r, &sess, retroID, kudosID)
	if err != nil {
		ownedEntryLookupError(w, r, "Failed to find owned kudos", err)
		return
	}
	recipientID, valid := requireFormID(w, r, "recipient_member_id")
	if !valid {
		return
	}
	message, valid := requireFormTextAllowEmpty(w, r, "message", maxKudosTextRunes)
	if !valid {
		return
	}
	err = h.retros.UpdateOwnedKudos(r.Context(), *sess.PersonalKey, sess.MemberID, retroID, kudosID, recipientID, message)
	if err != nil {
		if errors.Is(err, app.ErrEmptyText) {
			renderEmptyEntryError(h, w, r, &sess, retroID, "", kudosID, "", recipientID, message)
			return
		}
		if errors.Is(err, app.ErrKudosRecipientAlreadyNoted) {
			renderKudosEditConflict(h, w, r, &sess, retroID, kudosID, recipientID, message)
			return
		}
		entryMutationError(w, r, err)
		return
	}
	redirectAfterHTMX(w, r, boardMutationLocation(retroID, boardTabKey(domain.RetroColumn{ID: columnID, Kind: domain.ColumnKudos})))
}

func renderKudosEditConflict(h *Handler, w http.ResponseWriter, r *http.Request, sess *session, retroID, kudosID, recipientID domain.ID, message string) {
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if err != nil {
		internalError(w, r, "Failed to reload board after duplicate kudos", err)
		return
	}
	data, err := h.boardData(r, sess, &board, nil)
	if err != nil {
		internalError(w, r, "Failed to render board after duplicate kudos", err)
		return
	}
	data.Messages = []string{text(pageLanguage(r), "error.kudos_duplicate")}
	data.KudosEditDrafts[kudosID] = kudosEditDraft{
		Present: true, RecipientID: recipientID, Message: message,
		RecipientError: text(pageLanguage(r), "error.kudos_duplicate_other"),
	}
	data.EditEntryID = kudosID
	selectKudosTab(&data)
	h.renderStatusWithSession(r.Context(), w, "retro_board.html", data, http.StatusConflict, sess)
}

func (h *Handler) deleteRetroKudos(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeMemberPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	kudosID, valid := requireFormID(w, r, "entry_id")
	if !valid {
		return
	}
	columnID, err := h.ownedKudosColumn(r, &sess, retroID, kudosID)
	if err != nil {
		if h.refreshAfterDeleteFailure(w, r, retroID, err) {
			return
		}
		ownedEntryLookupError(w, r, "Failed to find owned kudos", err)
		return
	}
	if err := h.retros.DeleteOwnedKudos(r.Context(), *sess.PersonalKey, sess.MemberID, retroID, kudosID); err != nil {
		if h.refreshAfterDeleteFailure(w, r, retroID, err) {
			return
		}
		entryMutationError(w, r, err)
		return
	}
	if !refreshAfterHTMX(w, r) {
		//nolint:gosec // Цель строится из проверенного ID ретро и фиксированного ключа вкладки.
		http.Redirect(w, r, boardMutationLocation(retroID, boardTabKey(domain.RetroColumn{ID: columnID, Kind: domain.ColumnKudos})), http.StatusSeeOther)
	}
}

func (h *Handler) editRetroCard(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeMemberPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	cardID, valid := requireFormID(w, r, "entry_id")
	if !valid {
		return
	}
	columnID, err := h.ownedCardColumn(r, &sess, retroID, cardID)
	if err != nil {
		ownedEntryLookupError(w, r, "Failed to find owned card", err)
		return
	}
	body, valid := requireFormTextAllowEmpty(w, r, "body", maxCardTextRunes)
	if !valid {
		return
	}
	if err := h.retros.UpdateOwnedCard(r.Context(), *sess.PersonalKey, sess.MemberID, retroID, cardID, body); err != nil {
		if errors.Is(err, app.ErrEmptyText) {
			renderEmptyEntryError(h, w, r, &sess, retroID, cardID, "", columnID, "", body)
			return
		}
		entryMutationError(w, r, err)
		return
	}
	redirectAfterHTMX(w, r, boardMutationLocation(retroID, string(columnID)))
}

func renderEmptyEntryError(h *Handler, w http.ResponseWriter, r *http.Request, sess *session, retroID, cardID, kudosID, columnID, recipientID domain.ID, bodyText string) {
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if err != nil {
		internalError(w, r, "Failed to reload board after empty entry", err)
		return
	}
	data, err := h.boardData(r, sess, &board, nil)
	if err != nil {
		internalError(w, r, "Failed to render board after empty entry", err)
		return
	}
	if cardID != "" {
		data.CardEditDrafts[cardID] = cardEditDraft{Present: true, Body: bodyText, Error: text(pageLanguage(r), "error.kudos_empty")}
		data.EditEntryID = cardID
		selectBoardTabByColumnID(&data, columnID)
	}
	if kudosID != "" {
		data.KudosEditDrafts[kudosID] = kudosEditDraft{Present: true, RecipientID: recipientID, Message: bodyText, MessageError: text(pageLanguage(r), "error.kudos_empty")}
		data.EditEntryID = kudosID
		selectKudosTab(&data)
	}
	h.renderStatusWithSession(r.Context(), w, "retro_board.html", data, http.StatusBadRequest, sess)
}

func (h *Handler) deleteRetroCard(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeMemberPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	cardID, valid := requireFormID(w, r, "entry_id")
	if !valid {
		return
	}
	columnID, err := h.ownedCardColumn(r, &sess, retroID, cardID)
	if err != nil {
		if h.refreshAfterDeleteFailure(w, r, retroID, err) {
			return
		}
		ownedEntryLookupError(w, r, "Failed to find owned card", err)
		return
	}
	if err := h.retros.DeleteOwnedCard(r.Context(), *sess.PersonalKey, sess.MemberID, retroID, cardID); err != nil {
		if h.refreshAfterDeleteFailure(w, r, retroID, err) {
			return
		}
		entryMutationError(w, r, err)
		return
	}
	if !refreshAfterHTMX(w, r) {
		//nolint:gosec // Цель строится из проверенного ID ретро и ID его колонки.
		http.Redirect(w, r, boardMutationLocation(retroID, string(columnID)), http.StatusSeeOther)
	}
}

func (h *Handler) groupRetroEntries(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoardPost(w, r)
	if !ok {
		return
	}
	if sess.MemberID == "" {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	sourceKindValue, valid := requireFormEnum(w, r, "source_kind", string(app.GroupingCard), string(app.GroupingTheme))
	if !valid {
		return
	}
	targetKindValue, valid := requireFormEnum(w, r, "target_kind", string(app.GroupingCard), string(app.GroupingTheme))
	if !valid {
		return
	}
	sourceKind, targetKind := app.GroupingEntryKind(sourceKindValue), app.GroupingEntryKind(targetKindValue)
	sourceID, valid := requireFormID(w, r, "source_id")
	if !valid {
		return
	}
	targetID, valid := requireFormID(w, r, "target_id")
	if !valid {
		return
	}
	source := app.GroupingEntry{Kind: sourceKind, ID: sourceID}
	target := app.GroupingEntry{Kind: targetKind, ID: targetID}
	if err := h.retros.Group(r.Context(), sess.TeamID, retroID, source, target); err != nil {
		groupingMutationError(w, r, "Failed to group retrospective cards", err)
		return
	}
	respondToGroupingMutation(w, r, retroID)
}

func (h *Handler) removeCardFromGroup(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoardPost(w, r)
	if !ok {
		return
	}
	if sess.MemberID == "" {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	themeID, valid := requireFormID(w, r, "theme_id")
	if !valid {
		return
	}
	cardID, valid := requireFormID(w, r, "card_id")
	if !valid {
		return
	}
	if err := h.retros.RemoveCardFromGroup(r.Context(), sess.TeamID, retroID, themeID, cardID); err != nil {
		groupingMutationError(w, r, "Failed to remove retrospective card from group", err)
		return
	}
	respondToGroupingMutation(w, r, retroID)
}

func (h *Handler) updateGroupTitle(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoardPost(w, r)
	if !ok {
		return
	}
	if sess.MemberID == "" {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	themeID, valid := requireFormID(w, r, "theme_id")
	if !valid {
		return
	}
	title, valid := requireFormText(w, r, "title", maxGroupTitleRunes)
	if !valid {
		return
	}
	if err := h.retros.UpdateGroupTitle(r.Context(), sess.TeamID, retroID, themeID, title); err != nil {
		groupingMutationError(w, r, "Failed to update retrospective group title", err)
		return
	}
	respondToGroupingMutation(w, r, retroID)
}

func groupingMutationError(w http.ResponseWriter, r *http.Request, message string, err error) {
	switch {
	case errors.Is(err, app.ErrNotFound):
		writeNotFound(w, r)
	case errors.Is(err, app.ErrGroupingUnavailable):
		http.Error(w, text(pageLanguage(r), "error.grouping_unavailable"), http.StatusConflict)
	case errors.Is(err, app.ErrInvalidGrouping), errors.Is(err, app.ErrInvalidGroupTitle):
		writeFormError(w, r)
	default:
		internalError(w, r, message, err)
	}
}

func respondToGroupingMutation(w http.ResponseWriter, r *http.Request, retroID domain.ID) {
	if r.Header.Get("HX-Request") == "true" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, "/retrospectives/"+string(retroID), http.StatusSeeOther) //nolint:gosec // Редирект строится из ID маршрута текущего ретро.
}

func (h *Handler) renderBoard(ctx context.Context, w http.ResponseWriter, data *boardPageData, sess *session) {
	data.CardGroups = make(map[domain.ID][]domain.Card)
	for _, card := range data.Board.Cards {
		data.CardGroups[card.ColumnID] = append(data.CardGroups[card.ColumnID], card)
	}
	w.Header().Set("Cache-Control", "no-store")
	h.renderWithSession(ctx, w, "retro_board.html", data, sess)
}

func (h *Handler) boardFragment(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoard(w, r)
	if !ok {
		return
	}
	id := domain.ID(r.PathValue("id"))
	board, err := h.retros.Board(r.Context(), sess.TeamID, id)
	if err != nil {
		writeNotFound(w, r)
		return
	}
	votingKeyChanged, err := h.recordVotingBoardOpen(r, &sess, &board)
	if err != nil {
		internalError(w, r, "Failed to record voting board open", err)
		return
	}
	data, err := h.boardData(r, &sess, &board, &votingKeyChanged)
	if err != nil {
		internalError(w, r, "Failed to handle request", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	data.OOB = true
	h.render(r.Context(), w, "retro_board_fragment.html", data)
}

func (h *Handler) exportRetroResults(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoard(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if errors.Is(err, app.ErrNotFound) {
		writeNotFound(w, r)
		return
	}
	if err != nil {
		internalError(w, r, "Failed to load retrospective for results export", err)
		return
	}
	if board.Retro.Phase != domain.PhaseResults {
		writeNotFound(w, r)
		return
	}
	data, err := h.boardData(r, &sess, &board, nil)
	if err != nil {
		internalError(w, r, "Failed to prepare retrospective export", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", resultsExportContentDisposition(board.Retro.Title, pageLanguage(r)))
	if _, err := w.Write([]byte(renderResultsMarkdown(&data))); err != nil {
		slog.ErrorContext(r.Context(), "Failed to write retrospective results export", "reason", err)
	}
}

func (h *Handler) exportRetroResultsConfluence(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoard(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if errors.Is(err, app.ErrNotFound) {
		writeNotFound(w, r)
		return
	}
	if err != nil {
		internalError(w, r, "Failed to load retrospective for Confluence export", err)
		return
	}
	if board.Retro.Phase != domain.PhaseResults {
		writeNotFound(w, r)
		return
	}
	data, err := h.boardData(r, &sess, &board, nil)
	if err != nil {
		internalError(w, r, "Failed to prepare retrospective Confluence export", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", resultsExportContentDispositionExt(board.Retro.Title, pageLanguage(r), ".txt"))
	if _, err := w.Write([]byte(renderResultsConfluence(&data))); err != nil {
		slog.ErrorContext(r.Context(), "Failed to write retrospective Confluence export", "reason", err)
	}
}

func (h *Handler) boardData(r *http.Request, sess *session, board *domain.RetroBoard, votingKeyChangedOnOpen *bool) (boardPageData, error) {
	hasMember := sess.MemberID != "" && sess.PersonalKey != nil
	data := boardPageData{Board: *board, TeamName: sess.TeamName, Language: pageLanguage(r), CSRF: sess.CSRF, CanManageTeam: canManageTeam(&sess.Member), UserID: sess.MemberID, CanManage: canFacilitate(&sess.Member, &board.Retro), CanManageTimer: hasMember && sess.MemberID == board.Retro.FacilitatorMemberID, CanReassignFacilitator: hasMember && canFacilitate(&sess.Member, &board.Retro) && board.Retro.Phase != domain.PhaseResults, CanModerateEntries: canModerateEntries(&sess.Member, &board.Retro), CanManageActionItems: hasMember && canFacilitate(&sess.Member, &board.Retro) && board.Retro.Phase == domain.PhaseDiscussion, ShowActionItemsTab: board.Retro.Phase == domain.PhaseDiscussion || board.Retro.Phase == domain.PhaseResults, CanAddCards: hasMember && board.Retro.Phase == domain.PhaseCollect, CanGroup: hasMember && board.Retro.Phase == domain.PhaseGrouping, CardGroups: map[domain.ID][]domain.Card{}, ColumnItems: map[domain.ID][]boardColumnItem{}, KudosGroups: map[domain.ID][]kudosRecipientGroup{}, ColumnTitles: make(map[domain.ID]string), CardRemaining: make(map[domain.ID]int), VoteRemaining: make(map[domain.ID]int), OwnKudosVotes: make(map[domain.ID]bool), KudosReactions: make(map[domain.ID]kudosReactionMessageView), KudosRecipientsNoted: make(map[domain.ID]bool), KudosEditDrafts: make(map[domain.ID]kudosEditDraft), CardEditDrafts: make(map[domain.ID]cardEditDraft), ActionItemMemberAvatars: make(map[domain.ID]app.Member), ActionItemToggleAllowed: make(map[domain.ID]bool)}
	data.Timer = retroTimerPageState(board.Retro.Timer, board.Retro.Phase, time.Now().UTC().UnixMilli())
	if len(board.Columns) > 0 {
		data.SelectedTab = boardTabKey(board.Columns[0])
	}
	if board.Retro.Phase == domain.PhaseResults {
		data.SelectedTab = "results"
		data.ResultsHighlights = buildResultsHighlightsLanguage(board, 10, data.Language)
	}
	if hasMember {
		member, err := h.teams.ValidateMemberSession(r.Context(), sess.TeamID, sess.MemberID)
		if err != nil {
			return boardPageData{}, err
		}
		data.UserName = member.DisplayName
		data.UserAvatar = member
		if board.Retro.Phase == domain.PhaseVoting {
			if votingKeyChangedOnOpen != nil {
				data.VotingKeyChanged = *votingKeyChangedOnOpen
			} else {
				data.VotingKeyChanged, err = h.retros.VotingMemberKeyChanged(r.Context(), *sess.PersonalKey, sess.TeamID, board.Retro.ID, sess.MemberID)
				if err != nil {
					return boardPageData{}, err
				}
			}
			if data.VotingKeyChanged {
				data.Messages = append(data.Messages, text(pageLanguage(r), "common.password_changed_message"))
			}
		}
	}
	members, err := h.teams.ListMembers(r.Context(), sess.TeamID)
	if err != nil {
		return boardPageData{}, err
	}
	for i := range members {
		member := &members[i]
		data.ActionItemMemberAvatars[member.ID] = *member
		if member.ArchivedAt == nil {
			data.ActionItemMembers = append(data.ActionItemMembers, *member)
		}
		if member.ID == board.Retro.FacilitatorMemberID {
			data.FacilitatorName, data.Facilitator = member.DisplayName, *member
		}
		if hasMember && member.ID == sess.MemberID {
			data.UserAvatar = *member
		}
		if board.Retro.Phase == domain.PhaseCollect && hasMember && member.ArchivedAt == nil && member.ID != sess.MemberID {
			data.Members = append(data.Members, *member)
		}
	}
	teamRetros, err := h.retros.List(r.Context(), sess.TeamID)
	if err != nil {
		return boardPageData{}, fmt.Errorf("list retrospectives for action item permissions: %w", err)
	}
	for i := range data.Board.ActionItems {
		item := &data.Board.ActionItems[i]
		item.RetroTitle = board.Retro.Title
		item.RetroCreatedAt = board.Retro.CreatedAt
		item.RetroPhase = board.Retro.Phase
		item.RetroFacilitatorMemberID = board.Retro.FacilitatorMemberID
		item.Number = i + 1
		data.ActionItemToggleAllowed[item.ID] = canToggleActionItemStatus(&sess.Member, item, teamRetros)
	}
	if board.Retro.Phase == domain.PhaseDiscussion {
		data.PreviousActionItems, err = h.retros.ListTeamActionItems(r.Context(), sess.TeamID, "open", board.Retro.ID)
		if err != nil {
			return boardPageData{}, fmt.Errorf("list previous open action items: %w", err)
		}
		for i := range data.PreviousActionItems {
			item := &data.PreviousActionItems[i]
			data.ActionItemToggleAllowed[item.ID] = canToggleActionItemStatus(&sess.Member, item, teamRetros)
		}
	}
	for _, column := range board.Columns {
		data.ColumnTitles[column.ID] = columnTitle(data.Language, column)
	}
	if board.Retro.Phase == domain.PhaseCollect {
		data.CollectionProgress, err = h.retros.CollectionProgress(r.Context(), board.Retro.ID)
		if err != nil {
			return boardPageData{}, err
		}
		data.CollectionKudosCount = board.KudosCount
		for _, column := range board.Columns {
			if column.Kind == domain.ColumnRegular {
				data.CollectionCardCount += board.CardCounts[column.ID]
			}
		}
	}
	for _, c := range board.Cards {
		data.CardGroups[c.ColumnID] = append(data.CardGroups[c.ColumnID], c)
	}
	groupedCards := make(map[domain.ID]bool)
	for _, theme := range board.Themes {
		data.ColumnItems[theme.ColumnID] = append(data.ColumnItems[theme.ColumnID], boardColumnItem{IsTheme: true, Theme: theme, Position: theme.Position})
		for _, card := range theme.Cards {
			groupedCards[card.ID] = true
		}
	}
	for _, card := range board.Cards {
		if !groupedCards[card.ID] {
			position := 0
			if card.Position != nil {
				position = *card.Position
			}
			data.ColumnItems[card.ColumnID] = append(data.ColumnItems[card.ColumnID], boardColumnItem{Card: card, Position: position})
		}
	}
	for columnID := range data.ColumnItems {
		items := data.ColumnItems[columnID]
		sort.Slice(items, func(left, right int) bool {
			first, second := &items[left], &items[right]
			if board.Retro.Phase == domain.PhaseDiscussion || board.Retro.Phase == domain.PhaseResults {
				firstVotes, secondVotes := boardItemVoteCount(first), boardItemVoteCount(second)
				if firstVotes != secondVotes {
					return firstVotes > secondVotes
				}
			}
			if first.Position != second.Position {
				return first.Position < second.Position
			}
			firstID, secondID := first.Card.ID, second.Card.ID
			if first.IsTheme {
				firstID = first.Theme.ID
			}
			if second.IsTheme {
				secondID = second.Theme.ID
			}
			return firstID < secondID
		})
	}
	groupKudosByRecipient(board.Kudos, data.KudosGroups)
	var reactionState app.KudosReactionState
	if board.Retro.Phase == domain.PhaseVoting || board.Retro.Phase == domain.PhaseDiscussion || board.Retro.Phase == domain.PhaseResults {
		kudosIDs := make([]domain.ID, 0, len(board.Kudos))
		for index := range board.Kudos {
			kudosIDs = append(kudosIDs, board.Kudos[index].ID)
		}
		reactionState, err = h.retros.KudosReactionState(
			r.Context(), *sess.PersonalKey, sess.TeamID, board.Retro.ID, sess.MemberID, kudosIDs,
			board.Retro.Phase == domain.PhaseDiscussion || board.Retro.Phase == domain.PhaseResults,
		)
		if err != nil {
			return boardPageData{}, err
		}
	}
	if board.Retro.Phase == domain.PhaseVoting {
		data.CanVote = hasMember && !data.VotingKeyChanged
		data.CanMarkVotingDone = hasMember
		status, statusErr := h.retros.VotingStatus(r.Context(), *sess.PersonalKey, sess.TeamID, board.Retro.ID, sess.MemberID, hasMember, data.CanManage)
		if statusErr != nil {
			return boardPageData{}, statusErr
		}
		data.VoteBudget = status.Budget
		data.OwnVotes = status.OwnVotes
		data.OwnKudosVotes = status.OwnKudosVotes
		for _, column := range board.Columns {
			if column.Kind == domain.ColumnRegular {
				data.VoteRemaining[column.ID] = max(0, status.Budget-status.UsedByColumn[column.ID])
			}
		}
		data.KudosVoteBudget, data.KudosVoteUsed = status.KudosBudget, status.KudosUsed
		data.KudosVoteRemaining = max(0, status.KudosBudget-status.KudosUsed)
		data.VotingDoneCount, data.VotingParticipants = status.Done, status.Participants
		data.VotingNotDone = status.NotDoneMembers
		data.VotingNotDoneMore = max(0, len(data.VotingNotDone)-5)
		for memberIndex := range data.VotingNotDone {
			for teamMemberIndex := range members {
				if data.VotingNotDone[memberIndex].ID == members[teamMemberIndex].ID {
					data.VotingNotDone[memberIndex] = members[teamMemberIndex]
					break
				}
			}
		}
		data.VotingDone = status.IsDone
	}
	if board.Retro.Phase == domain.PhaseVoting || board.Retro.Phase == domain.PhaseDiscussion || board.Retro.Phase == domain.PhaseResults {
		reactionKinds := [...]struct {
			Kind  app.KudosReactionKind
			Emoji string
		}{
			{app.KudosReactionClap, "👏"},
			{app.KudosReactionHeart, "❤️"},
			{app.KudosReactionFire, "🔥"},
			{app.KudosReactionLaugh, "😂"},
		}
		canReact := hasMember && !data.VotingDone && (board.Retro.Phase == domain.PhaseVoting || board.Retro.Phase == domain.PhaseDiscussion)
		for index := range board.Kudos {
			kudos := &board.Kudos[index]
			canToggle := canReact && kudos.RecipientMemberID != sess.MemberID
			message := kudosReactionMessageView{}
			for _, reaction := range reactionKinds {
				own := reactionState.Own[kudos.ID][reaction.Kind]
				count := reactionState.Totals[kudos.ID][reaction.Kind]
				if board.Retro.Phase == domain.PhaseVoting {
					if own {
						message.Pills = append(message.Pills, kudosReactionPillView{Kind: reaction.Kind, Emoji: reaction.Emoji, Own: true, CanToggle: canToggle})
					}
				} else if count > 0 {
					message.Pills = append(message.Pills, kudosReactionPillView{Kind: reaction.Kind, Emoji: reaction.Emoji, Count: count, Own: own, CanToggle: canToggle, ShowCount: true})
				}
				if canToggle {
					message.Picker = append(message.Picker, kudosReactionPickerOption{Kind: reaction.Kind, Emoji: reaction.Emoji, Own: own})
				}
			}
			data.KudosReactions[kudos.ID] = message
		}
	}
	for columnID, groups := range data.KudosGroups {
		for i := range groups {
			groups[i].OwnVote = data.OwnKudosVotes[groups[i].MemberID]
			for itemIndex := range groups[i].Items {
				groups[i].VoteCount = groups[i].Items[itemIndex].VoteCount
				break
			}
			for memberIndex := range members {
				if members[memberIndex].ID == groups[i].MemberID {
					groups[i].Avatar = members[memberIndex]
					break
				}
			}
		}
		if board.Retro.Phase == domain.PhaseDiscussion || board.Retro.Phase == domain.PhaseResults {
			sortResultsKudos(groups)
		}
		data.KudosGroups[columnID] = groups
		if board.Retro.Phase == domain.PhaseResults {
			for _, column := range board.Columns {
				if column.ID == columnID && column.Kind == domain.ColumnKudos {
					data.ResultsKudos = groups
					break
				}
			}
		}
	}
	if board.Retro.Phase == domain.PhaseCollect && sess.MemberID != "" {
		usage, err := h.retros.QuotaUsage(r.Context(), *sess.PersonalKey, board.Retro.ID, sess.MemberID)
		if err != nil {
			return boardPageData{}, err
		}
		for _, column := range board.Columns {
			switch column.Kind {
			case domain.ColumnRegular:
				remaining := app.MaxCardsPerMemberPerColumn - usage[column.ID]
				if remaining < 0 {
					remaining = 0
				}
				data.CardRemaining[column.ID] = remaining
				data.CardAvailable = data.CardAvailable || remaining > 0
			case domain.ColumnKudos:
				data.KudosRemaining = app.MaxKudosPerMember - usage[column.ID]
				if data.KudosRemaining < 0 {
					data.KudosRemaining = 0
				}
				data.KudosAvailable = data.KudosRemaining > 0
			}
		}
		data.OwnCards, err = h.retros.OwnCards(r.Context(), *sess.PersonalKey, sess.TeamID, board.Retro.ID, sess.MemberID)
		if err != nil {
			return boardPageData{}, err
		}
		data.OwnKudos, err = h.retros.OwnKudos(r.Context(), *sess.PersonalKey, sess.TeamID, board.Retro.ID, sess.MemberID)
		if err != nil {
			return boardPageData{}, err
		}
		for index := range data.OwnKudos {
			kudos := &data.OwnKudos[index]
			data.KudosRecipientsNoted[kudos.RecipientMemberID] = true
		}
	}
	return data, nil
}

func (h *Handler) recordVotingBoardOpen(r *http.Request, sess *session, board *domain.RetroBoard) (bool, error) {
	if sess.MemberID == "" || sess.PersonalKey == nil || board.Retro.Phase != domain.PhaseVoting {
		return false, nil
	}
	changed, err := h.retros.EnsureVotingMemberKey(r.Context(), *sess.PersonalKey, sess.TeamID, board.Retro.ID, sess.MemberID)
	if !errors.Is(err, app.ErrVotingUnavailable) {
		return changed, err
	}
	latest, boardErr := h.retros.Board(r.Context(), sess.TeamID, board.Retro.ID)
	if boardErr != nil {
		return false, boardErr
	}
	if latest.Retro.Phase == domain.PhaseVoting {
		return false, err
	}
	*board = latest
	return false, nil
}

func boardItemVoteCount(item *boardColumnItem) int {
	var count *int
	if item.IsTheme {
		count = item.Theme.VoteCount
	} else {
		count = item.Card.VoteCount
	}
	if count == nil {
		return 0
	}
	return *count
}

func boardTabKey(column domain.RetroColumn) string {
	if column.Kind == domain.ColumnKudos {
		return "kudos"
	}
	return string(column.ID)
}

// groupKudosByRecipient сохраняет порядок получателей по первому случайному kudos.position,
// а порядок текстов внутри карточки оставляет таким же, как при раскрытии.
func groupKudosByRecipient(items []domain.Kudos, groups map[domain.ID][]kudosRecipientGroup) {
	indexes := make(map[domain.ID]map[domain.ID]int)
	for index := range items {
		item := &items[index]
		byRecipient := indexes[item.ColumnID]
		if byRecipient == nil {
			byRecipient = make(map[domain.ID]int)
			indexes[item.ColumnID] = byRecipient
		}
		index, exists := byRecipient[item.RecipientMemberID]
		if !exists {
			index = len(groups[item.ColumnID])
			byRecipient[item.RecipientMemberID] = index
			groups[item.ColumnID] = append(groups[item.ColumnID], kudosRecipientGroup{MemberID: item.RecipientMemberID, Name: item.RecipientName, Color: item.RecipientColor})
		}
		group := &groups[item.ColumnID][index]
		group.Count++
		group.Items = append(group.Items, *item)
	}
}

func retroTimerPageState(timer domain.RetroTimer, phase domain.RetroPhase, serverNowMillis int64) retroTimerPageData {
	if !timer.Active() || timer.Phase != phase {
		return retroTimerPageData{}
	}
	remaining := timer.RemainingMillis
	if timer.Running() {
		remaining = max(0, timer.EndAtMillis-serverNowMillis)
	}
	return retroTimerPageData{
		Active: true, Running: timer.Running(), Expired: remaining == 0, Phase: timer.Phase, ThemeID: timer.ThemeID,
		EndAtMillis: timer.EndAtMillis, RemainingMillis: remaining, ServerNowMillis: serverNowMillis,
		Display: fmt.Sprintf("%d:%02d", remaining/60_000, (remaining%60_000)/1000),
	}
}

func boardColumnCount(phase domain.RetroPhase, ownCards []domain.Card, ownKudos []domain.Kudos, cardGroups map[domain.ID][]domain.Card, kudosCount int, column domain.RetroColumn) int {
	if phase == domain.PhaseCollect {
		if column.Kind == domain.ColumnKudos {
			count := 0
			for index := range ownKudos {
				if ownKudos[index].ColumnID == column.ID {
					count++
				}
			}
			return count
		}
		count := 0
		for index := range ownCards {
			if ownCards[index].ColumnID == column.ID {
				count++
			}
		}
		return count
	}
	if column.Kind == domain.ColumnKudos {
		return kudosCount
	}
	return len(cardGroups[column.ID])
}

func (h *Handler) authorizeBoardPost(w http.ResponseWriter, r *http.Request) (session, bool) {
	sess, ok := h.authorizeBoard(w, r)
	if !ok {
		return session{}, false
	}
	if err := r.ParseForm(); err != nil {
		writeFormError(w, r)
		return session{}, false
	}
	if !validFormCSRF(r, sess.CSRF) {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return session{}, false
	}
	return sess, true
}

func (h *Handler) authorizeBoard(w http.ResponseWriter, r *http.Request) (session, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return session{}, false
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Expires <= time.Now().Unix() || sess.AccountID == "" {
		h.clearSessionCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return session{}, false
	}
	if sess.Role == "team-selection" {
		http.Redirect(w, r, "/teams", http.StatusSeeOther)
		return session{}, false
	}
	if err := h.validateAccountSession(r.Context(), &sess); err != nil {
		h.clearSessionCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return session{}, false
	}
	if sess.MemberID == "" {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return session{}, false
	}
	retroID, valid := requirePathID(w, r)
	if !valid {
		return session{}, false
	}
	if err := h.retros.AuthorizeTeam(r.Context(), sess.TeamID, retroID); err != nil {
		if errors.Is(err, app.ErrNotFound) {
			writeNotFound(w, r)
		} else {
			internalError(w, r, "Failed to authorize retrospective", err)
		}
		return session{}, false
	}
	return sess, true
}

func (h *Handler) authorizeMemberPost(w http.ResponseWriter, r *http.Request) (session, bool) {
	sess, ok := h.authorizeBoard(w, r)
	if !ok {
		return session{}, false
	}
	if sess.MemberID == "" {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return session{}, false
	}
	if err := r.ParseForm(); err != nil {
		writeFormError(w, r)
		return session{}, false
	}
	if !validFormCSRF(r, sess.CSRF) {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return session{}, false
	}
	return sess, true
}

func (h *Handler) authorizeSSE(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		http.Error(w, text(pageLanguage(r), "error.unauthorized"), http.StatusUnauthorized)
		return nil, false
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Expires <= time.Now().Unix() || sess.AccountID == "" {
		http.Error(w, text(pageLanguage(r), "error.unauthorized"), http.StatusUnauthorized)
		return nil, false
	}
	if sess.Role == "team-selection" {
		http.Error(w, text(pageLanguage(r), "error.unauthorized"), http.StatusUnauthorized)
		return nil, false
	}
	if err := h.validateAccountSession(r.Context(), &sess); err != nil {
		http.Error(w, text(pageLanguage(r), "error.unauthorized"), http.StatusUnauthorized)
		return nil, false
	}
	if sess.MemberID == "" {
		http.Error(w, text(pageLanguage(r), "error.unauthorized"), http.StatusUnauthorized)
		return nil, false
	}
	retroID := domain.ID(r.PathValue("id"))
	if err := h.retros.AuthorizeTeam(r.Context(), sess.TeamID, retroID); err != nil {
		writeNotFound(w, r)
		return nil, false
	}
	return []string{sse.Topic(retroID), sse.MemberTopic(sess.TeamID, sess.MemberID)}, true
}

func (h *Handler) retroEvents(w http.ResponseWriter, r *http.Request) {
	topics, ok := h.authorizeSSE(w, r)
	if !ok {
		return
	}
	h.events.ServeHTTP(w, r, topics...)
}
