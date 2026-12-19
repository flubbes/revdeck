package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/flubbes/revdeck/internal/board"
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

var (
	colorCoral   = lipgloss.Color("#ff7a59")
	colorAmber   = lipgloss.Color("#e5c07b")
	colorCyan    = lipgloss.Color("#79c7c5")
	colorGreen   = lipgloss.Color("#84c186")
	colorRed     = lipgloss.Color("#d47a7a")
	colorMuted   = lipgloss.Color("#8a8f98")
	colorSelectB = lipgloss.Color("#17334f")

	styleCoral     = lipgloss.NewStyle().Bold(true).Foreground(colorCoral)
	styleAmber     = lipgloss.NewStyle().Bold(true).Foreground(colorAmber)
	styleCyan      = lipgloss.NewStyle().Bold(true).Foreground(colorCyan)
	styleGreen     = lipgloss.NewStyle().Bold(true).Foreground(colorGreen)
	styleRedBold   = lipgloss.NewStyle().Bold(true).Foreground(colorRed)
	styleAdd       = lipgloss.NewStyle().Foreground(colorGreen)
	styleDel       = lipgloss.NewStyle().Foreground(colorRed)
	styleMuted     = lipgloss.NewStyle().Foreground(colorMuted)
	styleBold      = lipgloss.NewStyle().Bold(true)
	styleBorder    = lipgloss.NewStyle().Foreground(colorCyan)
	styleHeader    = lipgloss.NewStyle().Bold(true).Foreground(colorCyan)
	styleSelected  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#ffffff")).Background(colorSelectB)
	styleHelpKey   = lipgloss.NewStyle().Bold(true).Foreground(colorCyan)
	rowGap         = " "
	statusColWidth = 11
)

type palette struct{ color bool }

func (p palette) render(style lipgloss.Style, text string) string {
	if !p.color || text == "" {
		return text
	}
	return style.Render(text)
}

// ViewState describes the visible board and current selection.
type ViewState struct {
	Stale       map[string]time.Time
	Scope       string
	Items       []board.Item
	Errors      []board.RepoError
	FetchedAt   time.Time
	Loading     bool
	SelectedKey string
	Offset      int
	Spinner     int
	Message     string
}

func statusInfo(item board.Item, frame int) (string, lipgloss.Style) {
	if item.ChangesRequested || (item.StaleApproval && !item.Approved) {
		icon := "↻"
		if item.ChangesRequested {
			icon = "✗"
		}
		if item.Assigned() {
			icon = spinnerFrames[frame%len(spinnerFrames)]
		}
		if item.ChangesRequested {
			return icon + " changes", styleRedBold
		}
		return icon + " re-review", styleAmber
	}
	switch item.State() {
	case board.ApprovedInReview:
		return spinnerFrames[frame%len(spinnerFrames)] + " approved", styleGreen
	case board.Approved:
		return "✓ approved", styleGreen
	case board.InReviewNew, board.InReviewReviewed:
		return spinnerFrames[frame%len(spinnerFrames)] + " in review", styleCyan
	case board.Reviewed:
		return "◐ reviewed", styleAmber
	default:
		return "● new", styleCoral
	}
}

func loginList(names []string, limit int) string {
	cleaned := make([]string, 0, len(names))
	for _, name := range names {
		name = cleanText(name)
		if name != "" {
			cleaned = append(cleaned, "@"+name)
		}
	}
	if len(cleaned) == 0 {
		return ""
	}
	if len(cleaned) <= limit {
		return strings.Join(cleaned, ", ")
	}
	return strings.Join(cleaned[:limit], ", ") + fmt.Sprintf(" +%d", len(cleaned)-limit)
}

func whoInfo(item board.Item) (string, lipgloss.Style) {
	switch {
	case item.Assigned():
		return "→ " + loginList(item.Assignees, 2), styleCyan
	case item.Approved && len(item.Approvers) > 0:
		return "✓ " + loginList(item.Approvers, 2), styleGreen
	case item.Reviewed():
		return loginList(item.Reviewers, 2), styleAmber
	case cleanText(item.Author) != "":
		return "@" + cleanText(item.Author), styleMuted
	default:
		return "", styleMuted
	}
}

func ageLabel(updatedAt, now time.Time) string {
	if updatedAt.IsZero() || now.IsZero() {
		return "-"
	}
	duration := now.Sub(updatedAt)
	if duration < 0 {
		duration = 0
	}
	switch {
	case duration < time.Minute:
		return "now"
	case duration < time.Hour:
		return fmt.Sprintf("%dm", int(duration.Minutes()))
	case duration < 24*time.Hour:
		return fmt.Sprintf("%dh", int(duration.Hours()))
	default:
		return fmt.Sprintf("%dd", int(duration.Hours()/24))
	}
}

func cleanText(text string) string {
	text = strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\t':
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, text)
	return strings.TrimSpace(text)
}

func fitText(text string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(text, width, "…")
}

func padRight(text string, width int) string {
	text = fitText(text, width)
	if gap := width - ansi.StringWidth(text); gap > 0 {
		text += strings.Repeat(" ", gap)
	}
	return text
}

func padLeft(text string, width int) string {
	text = fitText(text, width)
	if gap := width - ansi.StringWidth(text); gap > 0 {
		text = strings.Repeat(" ", gap) + text
	}
	return text
}

func padStyled(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(text) > width {
		text = ansi.Truncate(text, width, "…")
	}
	if gap := width - ansi.StringWidth(text); gap > 0 {
		text += strings.Repeat(" ", gap)
	}
	return text
}

func displayRepo(item board.Item, showOwner bool) string {
	if showOwner {
		return item.Repository
	}
	if item.RepoName != "" {
		return item.RepoName
	}
	return item.Repository
}

func titleStyled(item board.Item, p palette) string {
	var b strings.Builder
	if item.Draft {
		b.WriteString(p.render(styleAmber, "[draft] "))
	}
	if item.Mergeable != nil && !*item.Mergeable {
		b.WriteString(p.render(styleRedBold, "[conflict] "))
	}
	title := cleanText(item.Title)
	if title == "" {
		title = "(no title)"
	}
	b.WriteString(title)
	return b.String()
}

type tableLayout struct {
	inner            int
	showOwner        bool
	showWho, showAge bool
	status, repo, pr int
	title, add, del  int
	lines, commits   int
	who, age         int
}

func computeTableLayout(items []board.Item, width int, now time.Time) tableLayout {
	if width <= 0 {
		width = 100
	}
	if width < 20 {
		width = 20
	}
	layout := tableLayout{
		inner:   width - 4,
		status:  statusColWidth,
		repo:    6,
		pr:      2,
		add:     3,
		del:     3,
		lines:   5,
		commits: 7,
		who:     3,
		age:     5,
	}
	owners := map[string]bool{}
	for _, item := range items {
		owners[item.Owner] = true
	}
	layout.showOwner = len(owners) > 1
	maxRepo := 4
	for _, item := range items {
		if w := ansi.StringWidth(cleanText(displayRepo(item, layout.showOwner))); w > maxRepo {
			maxRepo = w
		}
		if w := ansi.StringWidth(fmt.Sprintf("#%d", item.Number)); w > layout.pr {
			layout.pr = w
		}
		if w := ansi.StringWidth(fmt.Sprintf("+%d", item.Additions)); w > layout.add {
			layout.add = w
		}
		if w := ansi.StringWidth(fmt.Sprintf("−%d", item.Deletions)); w > layout.del {
			layout.del = w
		}
		if w := ansi.StringWidth(strconv.Itoa(item.LinesChanged())); w > layout.lines {
			layout.lines = w
		}
		if w := ansi.StringWidth(strconv.Itoa(item.Commits)); w > layout.commits {
			layout.commits = w
		}
		who, _ := whoInfo(item)
		if w := ansi.StringWidth(who); w > layout.who {
			layout.who = w
		}
		if w := ansi.StringWidth(ageLabel(item.UpdatedAt, now)); w > layout.age {
			layout.age = w
		}
	}
	layout.repo = max(6, min(maxRepo, 24))
	layout.who = min(layout.who, 18)
	layout.age = min(layout.age, 6)

	fixed := layout.status + layout.repo + layout.pr + layout.add + layout.del + layout.lines + layout.commits
	titleAvail := layout.inner - fixed - 7 // 8 basis columns, 7 gaps
	extra := layout.who + layout.age + 2
	if titleAvail-extra >= 22 {
		layout.showWho = true
		layout.showAge = true
		layout.title = titleAvail - extra
		return layout
	}
	if titleAvail < 10 {
		titleAvail += layout.add + layout.del + 2
		layout.add, layout.del = 0, 0
		if titleAvail < 6 {
			titleAvail += layout.status - 1
			layout.status = 1
		}
	}
	const minTitle = 20
	if titleAvail < minTitle {
		need := minTitle - titleAvail
		shrink := min(need, max(0, layout.repo-4))
		layout.repo -= shrink
		titleAvail += shrink
	}
	if titleAvail < 1 {
		titleAvail = 1
	}
	layout.title = titleAvail
	return layout
}

func wrapContent(text string, width int, selected bool, p palette) string {
	text = padStyled(text, width-4)
	border := p.render(styleBorder, "│")
	if selected {
		return p.render(styleSelected, "▌ "+text+" ") + border
	}
	return border + " " + text + " " + border
}

func renderDivider(width int, p palette) string {
	if width < 2 {
		return ""
	}
	return p.render(styleBorder, "├"+strings.Repeat("─", width-2)+"┤")
}

func renderBottomBorder(width int, p palette) string {
	if width < 2 {
		return ""
	}
	return p.render(styleBorder, "╰"+strings.Repeat("─", width-2)+"╯")
}

func renderTopBorder(state ViewState, p palette, width int) string {
	inside := max(1, width-2)
	baseLeft := "─ revdeck "
	scopeShown := ""
	info := strconv.Itoa(len(state.Items)) + " open"
	if state.Loading {
		if !state.FetchedAt.IsZero() {
			info += " · updated " + state.FetchedAt.Local().Format("15:04:05")
		}
		info += " · ↻ loading …"
	} else if !state.FetchedAt.IsZero() {
		info += " · updated " + state.FetchedAt.Local().Format("15:04:05")
	}
	maxInfo := inside - ansi.StringWidth(baseLeft) - 4
	if maxInfo < 0 {
		maxInfo = 0
	}
	info = fitText(info, maxInfo)
	rightPlain := " " + info + " ─"
	leftPlain := baseLeft
	if scope := cleanText(state.Scope); scope != "" {
		remain := inside - ansi.StringWidth(baseLeft) - ansi.StringWidth(rightPlain) - 1
		avail := remain - 3
		if avail >= 3 {
			scopeShown = fitText(scope, avail)
			leftPlain = baseLeft + "· " + scopeShown + " "
		}
	}
	fill := inside - ansi.StringWidth(leftPlain) - ansi.StringWidth(rightPlain)
	if fill < 0 {
		rightPlain = fitText(rightPlain, max(0, inside-ansi.StringWidth(leftPlain)))
		fill = inside - ansi.StringWidth(leftPlain) - ansi.StringWidth(rightPlain)
		if fill < 0 {
			fill = 0
		}
	}
	var leftStyled strings.Builder
	leftStyled.WriteString(p.render(styleBorder, "─ "))
	leftStyled.WriteString(p.render(styleBold, "revdeck"))
	if scopeShown != "" {
		leftStyled.WriteString(p.render(styleBorder, " · "))
		leftStyled.WriteString(p.render(styleBold, scopeShown))
		leftStyled.WriteString(" ")
	} else {
		leftStyled.WriteString(" ")
	}
	rightStyled := " " + p.render(styleMuted, info) + p.render(styleBorder, " ─")
	return p.render(styleBorder, "╭") +
		leftStyled.String() +
		p.render(styleBorder, strings.Repeat("─", fill)) +
		rightStyled +
		p.render(styleBorder, "╮")
}

func renderTableHeader(layout tableLayout, p palette, width int) string {
	type column struct {
		label string
		width int
		right bool
	}
	columns := []column{
		{"STATUS", layout.status, false},
		{"REPO", layout.repo, false},
		{"PR", layout.pr, true},
		{"TITLE", layout.title, false},
	}
	if layout.add > 0 {
		columns = append(columns, column{"ADD", layout.add, true}, column{"DEL", layout.del, true})
	}
	columns = append(columns, column{"LINES", layout.lines, true}, column{"COMMITS", layout.commits, true})
	if layout.showWho {
		columns = append(columns, column{"WHO", layout.who, false})
	}
	if layout.showAge {
		columns = append(columns, column{"AGE", layout.age, false})
	}
	styledCells := make([]string, len(columns))
	for index, column := range columns {
		raw := column.label
		if column.right {
			raw = padLeft(raw, column.width)
		} else {
			raw = padRight(raw, column.width)
		}
		styledCells[index] = p.render(styleHeader, raw)
	}
	return wrapContent(strings.Join(styledCells, rowGap), width, false, p)
}

func renderTableRow(item board.Item, selected bool, layout tableLayout, p palette, now time.Time, width int, frame int, stale bool) string {
	cells := make([]string, 0, 10)
	cellPalette := p
	if selected {
		cellPalette.color = false
	}
	left := func(text string, style lipgloss.Style, w int) {
		cells = append(cells, cellPalette.render(style, padRight(text, w)))
	}
	right := func(text string, style lipgloss.Style, w int) {
		cells = append(cells, cellPalette.render(style, padLeft(text, w)))
	}
	status, style := statusInfo(item, frame)
	if stale {
		status, style = "! stale", styleAmber
	}
	if layout.status == 1 {
		status = strings.Fields(status)[0]
	}
	left(status, style, layout.status)
	left(cleanText(displayRepo(item, layout.showOwner)), styleBold, layout.repo)
	right(fmt.Sprintf("#%d", item.Number), styleMuted, layout.pr)
	cells = append(cells, padStyled(titleStyled(item, cellPalette), layout.title))
	if layout.add > 0 {
		right(fmt.Sprintf("+%d", item.Additions), styleAdd, layout.add)
		right(fmt.Sprintf("−%d", item.Deletions), styleDel, layout.del)
	}
	cells = append(cells, padLeft(strconv.Itoa(item.LinesChanged()), layout.lines), padLeft(strconv.Itoa(item.Commits), layout.commits))
	if layout.showWho {
		who, style := whoInfo(item)
		left(who, style, layout.who)
	}
	if layout.showAge {
		left(ageLabel(item.UpdatedAt, now), styleMuted, layout.age)
	}
	row := strings.Join(cells, rowGap)
	return wrapContent(row, width, selected, p)
}

func messageRow(text string, style lipgloss.Style, p palette, width int) string {
	plain := padRight(cleanText(text), max(1, width-4))
	styled := p.render(style, plain)
	return wrapContent(styled, width, false, p)
}

func renderErrorRow(errors []board.RepoError, p palette, width int) string {
	if len(errors) == 0 {
		return ""
	}
	first := errors[0]
	noun := "errors"
	if len(errors) == 1 {
		noun = "error"
	}
	text := fmt.Sprintf("⚠ %d %s · %s: %s", len(errors), noun, cleanText(first.Repository), cleanText(first.Err.Error()))
	if len(errors) > 1 {
		text += fmt.Sprintf(" (+%d more)", len(errors)-1)
	}
	return messageRow(text, styleAmber, p, width)
}

func selectedItemIndex(items []board.Item, key string) int {
	for index, item := range items {
		if item.Key() == key {
			return index
		}
	}
	return -1
}

func listCapacity(state ViewState, height int) int {
	if height <= 0 {
		height = defaultHeight
	}
	chrome := 7 // borders, header, dividers, selection and help
	if len(state.Errors) > 0 {
		chrome++
	}
	return max(1, height-chrome)
}

func renderFooterLine(state ViewState, p palette, width int, selectedIndex int) string {
	inner := max(1, width-4)
	plain := strings.Repeat(" ", inner)
	styled := plain
	if state.Message != "" {
		plain = padRight(cleanText(state.Message), inner)
		styled = p.render(styleAmber, plain)
	} else if selectedIndex >= 0 && selectedIndex < len(state.Items) {
		item := state.Items[selectedIndex]
		if last := state.Stale[item.Repository]; !last.IsZero() {
			return messageRow("! stale · "+last.Local().Format("15:04:05")+" · "+item.Repository, styleAmber, p, width)
		}
		raw := "Selected: " + cleanText(item.Repository) + " #" + strconv.Itoa(item.Number)
		if url := cleanText(item.URL); url != "" {
			raw += " · " + url
		}
		plain = padRight(raw, inner)
		styled = p.render(styleMuted, plain)
	}
	return wrapContent(styled, width, false, p)
}

func renderHelp(p palette) string {
	parts := []struct {
		text string
		key  bool
	}{
		{"↑↓/jk", true}, {" select · ", false},
		{"o", true}, {" open · ", false},
		{"r", true}, {" refresh · ", false},
		{"q", true}, {" quit", false},
	}
	var styled strings.Builder
	for _, part := range parts {
		if part.key {
			styled.WriteString(p.render(styleHelpKey, part.text))
		} else {
			styled.WriteString(p.render(styleMuted, part.text))
		}
	}
	return styled.String()
}

func renderFooter(state ViewState, p palette, width int, selectedIndex int) []string {
	return []string{
		renderDivider(width, p),
		renderFooterLine(state, p, width, selectedIndex),
		wrapContent(renderHelp(p), width, false, p),
		renderBottomBorder(width, p),
	}
}

func renderView(state ViewState, width, height int, color bool, now time.Time, layout tableLayout) string {
	p := palette{color: color}
	width = max(20, width)
	if height <= 0 {
		height = defaultHeight
	}
	listHeight := listCapacity(state, height)
	offset := min(max(0, state.Offset), max(0, len(state.Items)-listHeight))
	selectedIndex := selectedItemIndex(state.Items, state.SelectedKey)
	lines := make([]string, 0, height)
	lines = append(lines, renderTopBorder(state, p, width))
	lines = append(lines, renderTableHeader(layout, p, width))
	lines = append(lines, renderDivider(width, p))
	if len(state.Errors) > 0 {
		lines = append(lines, renderErrorRow(state.Errors, p, width))
	}

	renderedRows := 0
	if len(state.Items) > 0 {
		end := min(len(state.Items), offset+listHeight)
		for index := offset; index < end && renderedRows < listHeight; index++ {
			item := state.Items[index]
			lines = append(lines, renderTableRow(item, item.Key() == state.SelectedKey, layout, p, now, width, state.Spinner, !state.Stale[item.Repository].IsZero()))
			renderedRows++
		}
	} else {
		message := "No open pull requests."
		style := styleMuted
		if state.Loading {
			message = "Loading pull requests …"
		} else if len(state.Errors) > 0 {
			message = "No pull requests loaded."
		}
		lines = append(lines, messageRow(message, style, p, width))
		renderedRows = 1
	}
	for renderedRows < listHeight {
		lines = append(lines, wrapContent("", width, false, p))
		renderedRows++
	}
	lines = append(lines, renderFooter(state, p, width, selectedIndex)...)
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}

// RenderStatic renders a non-interactive snapshot (used by --once).
func RenderStatic(state ViewState, width int, color bool, now time.Time) string {
	if width <= 0 {
		width = 120
	}
	if width < 20 {
		width = 20
	}
	state.Loading = false
	state.SelectedKey = ""
	state.Message = ""
	p := palette{color: color}
	layout := computeTableLayout(state.Items, width, now)
	lines := []string{
		renderTopBorder(state, p, width),
		renderTableHeader(layout, p, width),
		renderDivider(width, p),
	}
	if len(state.Errors) > 0 {
		lines = append(lines, renderErrorRow(state.Errors, p, width))
	}
	if len(state.Items) == 0 {
		message := "No open pull requests."
		if len(state.Errors) > 0 {
			message = "No pull requests loaded."
		}
		lines = append(lines, messageRow(message, styleMuted, p, width))
	}
	for _, item := range state.Items {
		lines = append(lines, renderTableRow(item, false, layout, p, now, width, state.Spinner, false))
	}
	lines = append(lines, renderBottomBorder(width, p))
	return strings.Join(lines, "\n")
}
