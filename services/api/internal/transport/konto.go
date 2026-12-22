package transport

// The Konto (docs/design/konto.md, Seb 2026-12-03): each person's running
// account with everyone they owe or who owes them, and a game's shares and
// expenses, which those who took part may change.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/seburgi/padel-kaernten/services/api/internal/games"
	"github.com/seburgi/padel-kaernten/services/api/internal/notify"
	"github.com/seburgi/padel-kaernten/services/api/internal/platform/idempotency"
	"github.com/seburgi/padel-kaernten/services/api/internal/platform/problem"
	"github.com/seburgi/padel-kaernten/services/api/internal/transport/gen"
)

// KontoEntries is how many movements the account hands out.
const KontoEntries = 200

// known is the people of every group by address, and who shares a group
// with whom: the names on an account, and whom one may pay.
type known struct {
	name     map[string]string
	together map[string]map[string]bool
}

func (h *Handler) known(ctx context.Context) (known, error) {
	all, err := h.Groups.All(ctx)
	if err != nil {
		return known{}, err
	}
	k := known{name: map[string]string{}, together: map[string]map[string]bool{}}
	for _, g := range all {
		for _, m := range g.List {
			k.name[m.Email] = m.Name
			if k.together[m.Email] == nil {
				k.together[m.Email] = map[string]bool{}
			}
			for _, o := range g.List {
				k.together[m.Email][o.Email] = true
			}
		}
	}
	return k, nil
}

func (k known) person(email string) gen.Person {
	if email == "app" {
		return gen.Person{Email: "app", Name: "App"}
	}
	return gen.Person{Email: email, Name: k.name[email]}
}

func money(cents int) gen.Money { return gen.Money{Amount: cents, Currency: "EUR"} }

// entryOut is a movement as viewer sees it.
func entryOut(e games.Entry, viewer string, k known) gen.KontoEntry {
	other, amount := e.Creditor, -e.Now
	if e.Creditor == viewer {
		other, amount = e.Debtor, e.Now
	}
	if e.Kind == games.KindPayment && e.Rejected {
		amount = 0
	}
	out := gen.KontoEntry{Id: e.ID, Kind: e.Kind, Other: k.person(other), Amount: money(amount), By: k.person(e.By),
		At: e.At.UTC(), Rejected: e.Rejected, ToMe: e.Creditor == viewer,
		CanReject: e.Kind == games.KindPayment && !e.Rejected && e.Creditor == viewer && e.By != viewer}
	if e.GameID != 0 {
		out.GameId = &e.GameID
		if e.Day != "" {
			d := date(e.Day)
			out.Day, out.Start, out.VenueName = &d, &e.Start, &e.VenueName
		}
	}
	if e.Note != "" {
		out.Note = &e.Note
	}
	return out
}

// GetKonto is the signed-in person's account.
func (h *Handler) GetKonto(w http.ResponseWriter, r *http.Request) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	entries, balances, err := h.Games.Konto(r.Context(), email, KontoEntries)
	if err != nil {
		h.internal(w, r, "reading the account", err)
		return
	}
	k, err := h.known(r.Context())
	if err != nil {
		h.internal(w, r, "reading the groups", err)
		return
	}
	out := gen.Konto{Balances: []gen.Balance{}, Entries: make([]gen.KontoEntry, 0, len(entries)), People: []gen.Person{}}
	for other := range k.together[email] {
		if other != email {
			out.People = append(out.People, k.person(other))
		}
	}
	slices.SortFunc(out.People, func(a, b gen.Person) int {
		return strings.Compare(strings.ToLower(a.Name+"\x00"+a.Email), strings.ToLower(b.Name+"\x00"+b.Email))
	})
	for other, cents := range balances {
		out.Balances = append(out.Balances, gen.Balance{Person: k.person(other), Amount: money(cents)})
	}
	slices.SortFunc(out.Balances, func(a, b gen.Balance) int {
		if d := abs(b.Amount.Amount) - abs(a.Amount.Amount); d != 0 {
			return d
		}
		return strings.Compare(a.Person.Email, b.Person.Email)
	})
	for _, e := range entries {
		out.Entries = append(out.Entries, entryOut(e, email, k))
	}
	coming, err := h.Games.Coming(r.Context(), email)
	if err != nil {
		h.internal(w, r, "reading the coming shares", err)
		return
	}
	out.Coming = make([]gen.KontoEntry, 0, len(coming))
	for _, e := range coming {
		c := entryOut(e, email, k)
		c.At = startsAt(games.Game{Day: e.Day, Start: e.Start}).UTC()
		out.Coming = append(out.Coming, c)
	}
	writeJSON(w, http.StatusOK, out)
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// AddPayment enters money that went to someone (to) or came from someone (from).
func (h *Handler) AddPayment(w http.ResponseWriter, r *http.Request, params gen.AddPaymentParams) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	var body gen.NewPayment
	if !decode(w, r, &body) {
		return
	}
	if (body.To == nil) == (body.From == nil) {
		h.kontoError(w, r, games.ErrInvalid)
		return
	}
	other, toOther := body.From, false
	if body.To != nil {
		other, toOther = body.To, true
	}
	who := strings.ToLower(strings.TrimSpace(*other))
	k, err := h.known(r.Context())
	if err != nil {
		h.internal(w, r, "reading the groups", err)
		return
	}
	if !k.together[email][who] {
		problem.Write(w, problem.New(http.StatusConflict, "not-together", "Only someone you share a group with", ""))
		return
	}
	note := ""
	if body.Note != nil {
		note = *body.Note
	}
	e, err := h.Games.Pay(r.Context(), email, params.IdempotencyKey.String(), who, toOther, body.Amount, note)
	if err != nil {
		h.kontoError(w, r, err)
		return
	}
	if toOther && e.By == email {
		h.tellKonto(r.Context(), fmt.Sprintf("pay-%d", e.ID), []string{who}, "/konto",
			fmt.Sprintf("%s hat dir %s überwiesen", nameOr(k, email), euroText(-e.Cents)),
			"Steht schon auf eurem Konto. Kam nichts an, tipp im Konto auf „Nicht angekommen“.")
	}
	writeJSON(w, http.StatusCreated, entryOut(e, email, k))
}

// RejectPayment says a payment to the signed-in person never came.
func (h *Handler) RejectPayment(w http.ResponseWriter, r *http.Request, id int64, params gen.RejectPaymentParams) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	e, err := h.Games.Reject(r.Context(), email, params.IdempotencyKey.String(), id)
	if err != nil {
		h.kontoError(w, r, err)
		return
	}
	k, err := h.known(r.Context())
	if err != nil {
		h.internal(w, r, "reading the groups", err)
		return
	}
	h.tellKonto(r.Context(), fmt.Sprintf("reject-%d", e.ID), []string{e.Debtor}, "/konto",
		fmt.Sprintf("%s: %s nicht angekommen", nameOr(k, email), euroText(-e.Cents)),
		"Die Überweisung zählt auf eurem Konto nicht mehr. Klärt es bitte miteinander.")
	writeJSON(w, http.StatusOK, entryOut(e, email, k))
}

// GetGameKonto is a game's shares and expenses.
func (h *Handler) GetGameKonto(w http.ResponseWriter, r *http.Request, id gen.GameId) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	g, l, err := h.Games.GameKonto(r.Context(), email, id)
	h.answerGameKonto(w, r, http.StatusOK, g, l, err)
}

// ChangeGameLine sets a share or part of a game to another amount.
func (h *Handler) ChangeGameLine(w http.ResponseWriter, r *http.Request, id gen.GameId, entry int64, params gen.ChangeGameLineParams) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	var body gen.LineChange
	if !decode(w, r, &body) {
		return
	}
	if _, err := h.Games.ChangeLine(r.Context(), email, params.IdempotencyKey.String(), id, entry, body.Amount); err != nil {
		h.kontoError(w, r, err)
		return
	}
	g, l, err := h.Games.GameKonto(r.Context(), email, id)
	h.answerGameKonto(w, r, http.StatusOK, g, l, err)
}

// AddExpense enters what someone paid for others after a game.
func (h *Handler) AddExpense(w http.ResponseWriter, r *http.Request, id gen.GameId, params gen.AddExpenseParams) {
	email, ok := h.person(w, r)
	if !ok {
		return
	}
	var body gen.NewExpense
	if !decode(w, r, &body) {
		return
	}
	payer := ""
	if body.Payer != nil {
		payer = strings.ToLower(strings.TrimSpace(*body.Payer))
	}
	parts := make([]games.Part, len(body.Parts))
	for i, p := range body.Parts {
		parts[i] = games.Part{Email: strings.ToLower(strings.TrimSpace(p.Email)), Cents: p.Amount}
	}
	g, err := h.Games.AddExpense(r.Context(), email, params.IdempotencyKey.String(), id, payer, body.Note, parts)
	if err != nil {
		h.kontoError(w, r, err)
		return
	}
	g, l, err := h.Games.GameKonto(r.Context(), email, g.ID)
	h.answerGameKonto(w, r, http.StatusCreated, g, l, err)
}

func (h *Handler) answerGameKonto(w http.ResponseWriter, r *http.Request, status int, g games.Game, l games.Lines, err error) {
	if err != nil {
		h.kontoError(w, r, err)
		return
	}
	k, err := h.known(r.Context())
	if err != nil {
		h.internal(w, r, "reading the groups", err)
		return
	}
	out := gen.GameKonto{Lines: make([]gen.KontoLine, 0, len(l.Entries)), Expenses: []gen.ExpenseInfo{}, People: []gen.Person{}}
	for _, e := range l.Entries {
		line := gen.KontoLine{Id: e.ID, Kind: e.Kind, Debtor: k.person(e.Debtor), Creditor: k.person(e.Creditor),
			Amount: money(e.Now), Changed: e.Now != e.Cents}
		if e.ExpenseID != 0 {
			line.ExpenseId = &e.ExpenseID
		}
		out.Lines = append(out.Lines, line)
	}
	ids := make([]int64, 0, len(l.Expenses))
	for id := range l.Expenses {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		x := l.Expenses[id]
		out.Expenses = append(out.Expenses, gen.ExpenseInfo{Id: x.ID, Payer: k.person(x.Payer), Note: x.Note,
			By: k.person(x.By), At: x.At.UTC()})
	}
	seen := map[string]bool{}
	for _, e := range append([]string{g.BookedBy, g.ProposedBy}, lineupEmails(g)...) {
		if !seen[e] && games.TakesPart(g, e) {
			seen[e] = true
			out.People = append(out.People, k.person(e))
		}
	}
	writeJSON(w, status, out)
}

func lineupEmails(g games.Game) []string {
	out := make([]string, len(g.Lineup))
	for i, p := range g.Lineup {
		out[i] = p.Email
	}
	return out
}

func nameOr(k known, email string) string {
	if n := k.name[email]; n != "" {
		return n
	}
	return email
}

// tellKonto pushes a message about the account to people, through the queue.
func (h *Handler) tellKonto(ctx context.Context, name string, to []string, url, title, body string) {
	if h.Queue == nil || len(to) == 0 {
		return
	}
	m := notify.Message{To: to, Title: title, Body: body, Kind: notify.KindGame, URL: url, Tag: "konto"}
	if err := h.Queue.Enqueue(ctx, "konto-"+name, m); err != nil {
		h.Log.ErrorContext(ctx, "notify: enqueue", "error", err, "what", name)
	}
}

func (h *Handler) kontoError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, games.ErrNotTakingPart):
		problem.Write(w, problem.New(http.StatusForbidden, "not-taking-part", "Only those who took part in the game", ""))
	case errors.Is(err, games.ErrNotCreditor):
		problem.Write(w, problem.New(http.StatusForbidden, "not-creditor", "Only whoever received it, for a payment the payer entered", ""))
	case errors.Is(err, games.ErrNoEntry):
		problem.Write(w, problem.New(http.StatusNotFound, "no-entry", "No such entry", ""))
	case errors.Is(err, games.ErrInvalid):
		problem.Write(w, problem.New(http.StatusBadRequest, "invalid-konto",
			"Amounts from 1 cent to 1000 €, never to oneself; an expense with a note and at least one part, not the payer's", ""))
	case errors.Is(err, idempotency.ErrKeyReused):
		keyReused(w)
	default:
		h.gameError(w, r, err)
	}
}
