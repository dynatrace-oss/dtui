package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

func TestMarkdownTooComplex(t *testing.T) {
	var nestedList strings.Builder
	for depth := range 9 {
		nestedList.WriteString(strings.Repeat("  ", depth))
		nestedList.WriteString("- item\n")
	}
	flat := "Paragraphs with ordinary words.\n\n" +
		"- shallow list\n  - nested item\n\n" +
		"| name | value |\n| --- | --- |\n| synthetic | 42 |\n\n" +
		"```\nsynthetic code block\n```\n\n"
	flat += strings.Repeat("ordinary paragraph words and values\n\n", 600)
	flat = flat[:16*1024]
	repeatedQuotes := strings.Repeat(strings.Repeat("> ", 8)+"x\n\n", 4096/20)
	repeatedQuotes += strings.Repeat(" ", 4096-len(repeatedQuotes))

	tests := []struct {
		name       string
		text       string
		tooComplex bool
	}{
		{
			name: "depth eight blockquote",
			text: strings.Repeat("> ", 8) + "x",
		},
		{
			name:       "depth nine blockquote",
			text:       strings.Repeat("> ", 9) + "x",
			tooComplex: true,
		},
		{
			name:       "depth nine nested list",
			text:       nestedList.String(),
			tooComplex: true,
		},
		{
			name:       "indented fence does not hide blockquotes",
			text:       "\n    ```\n" + strings.Repeat("> ", 40) + "x",
			tooComplex: true,
		},
		{
			name:       "backtick in fence info does not hide blockquotes",
			text:       "``` info ` tick\n" + strings.Repeat("> ", 40) + "x",
			tooComplex: true,
		},
		{
			name: "deep blockquote inside fence",
			text: "```\n" + strings.Repeat("> ", 16) + "x\n```",
		},
		{
			name:       "repeated eight-deep quote blocks exceed cost budget",
			text:       repeatedQuotes,
			tooComplex: true,
		},
		{name: "plain 16 KiB document", text: flat},
		{name: "256-rune token", text: strings.Repeat("x", 256)},
		{
			name:       "257-rune token",
			text:       strings.Repeat("x", 257),
			tooComplex: true,
		},
		{name: "ordinary paragraphs", text: "first paragraph with several words\n\nsecond paragraph with more words"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := markdownTooComplex(tt.text); got != tt.tooComplex {
				t.Fatalf("markdownTooComplex() = %t, want %t", got, tt.tooComplex)
			}
		})
	}
	if got := markdownASTMetrics("> > - x").maxDepth; got != 3 {
		t.Errorf("markdown AST depth for combined containers = %d, want 3", got)
	}
}

func TestMarkdownCostThresholdIsInclusive(t *testing.T) {
	var input strings.Builder
	remaining := maxMarkdownCost
	for remaining > 0 {
		if input.Len() > 0 {
			input.WriteByte(' ')
			remaining--
		}
		wordLength := min(maxMarkdownTokenRunes, remaining)
		input.WriteString(strings.Repeat("x", wordLength))
		remaining -= wordLength
	}
	if got := markdownASTMetrics(input.String()).cost; got != maxMarkdownCost {
		t.Fatalf("markdown AST cost = %d, want exact budget %d", got, maxMarkdownCost)
	}
	if markdownTooComplex(input.String()) {
		t.Fatal("markdown at the exact cost budget was rejected")
	}
}

func TestAddMarkdownCostUsesDepthSquaredWeightAndInclusiveBudget(t *testing.T) {
	for _, depth := range []int{0, 2, 4, 6, 8} {
		metrics := markdownCostMetrics{}
		if addMarkdownCost(&metrics, 3, depth) {
			t.Fatalf("addMarkdownCost rejected depth %d below the budget", depth)
		}
		want := 3 * (depth + 1) * (depth + 1)
		if metrics.cost != want {
			t.Errorf("cost at depth %d = %d, want %d", depth, metrics.cost, want)
		}
	}

	metrics := markdownCostMetrics{cost: maxMarkdownCost - 4}
	if addMarkdownCost(&metrics, 1, 1) || metrics.cost != maxMarkdownCost {
		t.Fatalf("exact-cost addition = (%d, %t), want (%d, false)",
			metrics.cost, metrics.cost > maxMarkdownCost, maxMarkdownCost)
	}
	if !addMarkdownCost(&metrics, 1, 0) || metrics.cost != maxMarkdownCost+1 {
		t.Fatalf("over-budget addition = (%d), want %d and rejected",
			metrics.cost, maxMarkdownCost+1)
	}
	metrics = markdownCostMetrics{cost: maxMarkdownCost - 2}
	if !addMarkdownCost(&metrics, 1, 1) || metrics.cost != maxMarkdownCost+1 {
		t.Fatalf("saturated over-budget addition = (%d), want %d and rejected",
			metrics.cost, maxMarkdownCost+1)
	}
}

func TestRenderGlamourMarkdownRejectsComplexInput(t *testing.T) {
	tests := []struct {
		name string
		text string
	}{
		{name: "long token", text: strings.Repeat("x", maxMarkdownTokenRunes+1)},
		{name: "deep blockquote", text: strings.Repeat("> ", 9) + "x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rendered, err := renderGlamourMarkdown(tt.text, 80, "light")
			if !errors.Is(err, errMarkdownTooComplex) || rendered != "" {
				t.Fatalf("renderGlamourMarkdown() = (%q, %v), want empty output and complexity error", rendered, err)
			}
		})
	}
}

func TestDashboardMarkdownPathologicalInputsShowPlainTextFallback(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{name: "single no-space token", raw: strings.Repeat("x", 200*1024)},
	}
	for _, tt := range tests {
		for _, zoomed := range []bool{false, true} {
			zoomed := zoomed
			t.Run(fmt.Sprintf("%s/zoom=%t", tt.name, zoomed), func(t *testing.T) {
				st := &tileRenderState{entry: catalog.DashboardTileEntry{
					ID: "synthetic-markdown",
					Tile: catalog.DashboardTile{
						Type: "markdown", Content: tt.raw,
					},
				}}
				rendered := ansi.Strip(strings.Join(completeMarkdownTileForTest(t, st, 80, 6, zoomed), "\n"))
				if !strings.Contains(rendered, "shown as plain text (markdown too complex)") {
					t.Errorf("complex markdown was not marked as plain text: %q", rendered[:min(len(rendered), 200)])
				}
			})
		}
	}
}

func TestDashboardMarkdownInputLimit(t *testing.T) {
	for _, tc := range []struct {
		name     string
		width    int
		maxLines int
		zoomed   bool
		want     int
	}{
		{name: "minimum grid budget", width: 80, maxLines: 6, want: 4096},
		{name: "grid budget", width: 100, maxLines: 9, want: 7200},
		{name: "clamped grid dimensions", width: 5000, maxLines: 500, want: 1000 * 200 * 8},
		{name: "zoom budget", width: 80, maxLines: 6, zoomed: true, want: 16 * 1024},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := dashboardMarkdownInputLimit(tc.width, tc.maxLines, tc.zoomed); got != tc.want {
				t.Fatalf("dashboardMarkdownInputLimit(%d, %d, %t) = %d, want %d",
					tc.width, tc.maxLines, tc.zoomed, got, tc.want)
			}
		})
	}
}

func TestMarkdownKilobytesRoundsUp(t *testing.T) {
	for _, tc := range []struct {
		size int
		want int
	}{
		{size: 0, want: 0},
		{size: 1, want: 1},
		{size: 1024, want: 1},
		{size: 1025, want: 2},
	} {
		if got := markdownKilobytes(tc.size); got != tc.want {
			t.Errorf("markdownKilobytes(%d) = %d, want %d", tc.size, got, tc.want)
		}
	}
}

func TestDashboardMarkdownNotesAppearFirstAndWrap(t *testing.T) {
	complex := &tileRenderState{entry: catalog.DashboardTileEntry{
		ID: "synthetic-complex-note",
		Tile: catalog.DashboardTile{
			Type: "markdown", Content: strings.Repeat("> ", 9) + "synthetic content",
		},
	}}
	complexLines := strings.Split(
		ansi.Strip(strings.Join(completeMarkdownTileForTest(t, complex, 20, 6, true), "\n")),
		"\n",
	)
	complexNote := strings.Join(wrapLines("shown as plain text (markdown too complex)", 20), "\n")
	if !strings.HasPrefix(strings.Join(complexLines, "\n"), complexNote) {
		t.Fatalf("plain-text note was not wrapped at the top of zoom: %q", strings.Join(complexLines, "\n"))
	}
	gridLines := ansi.Strip(strings.Join(completeMarkdownTileForTest(t, complex, 80, 1, false), "\n"))
	if lines := strings.Split(gridLines, "\n"); len(lines) != 1 ||
		!strings.Contains(lines[0], "shown as plain text (markdown too complex)") {
		t.Fatalf("grid notes must count toward maxLines: %q", gridLines)
	}

	raw := strings.Repeat("synthetic words in a normal paragraph\n", 700)
	truncated := &tileRenderState{entry: catalog.DashboardTileEntry{
		ID: "synthetic-truncation-note",
		Tile: catalog.DashboardTile{
			Type: "markdown", Content: raw,
		},
	}}
	shown, _ := truncateDashboardMarkdown(strings.TrimSpace(raw), maxZoomMarkdownBytes)
	wantTruncation := fmt.Sprintf(
		"markdown truncated (showing %d of %d KB); press o for the full tile",
		markdownKilobytes(len(shown)),
		markdownKilobytes(len(raw)),
	)
	truncationLines := strings.Split(
		ansi.Strip(strings.Join(completeMarkdownTileForTest(t, truncated, 20, 6, true), "\n")),
		"\n",
	)
	truncationNote := strings.Join(wrapLines(wantTruncation, 20), "\n")
	if !strings.HasPrefix(strings.Join(truncationLines, "\n"), truncationNote) {
		t.Fatalf("truncation note was not wrapped at the top of zoom: %q", strings.Join(truncationLines, "\n"))
	}
	for _, tc := range []struct {
		lines     []string
		noteLines []string
	}{
		{lines: complexLines, noteLines: wrapLines("shown as plain text (markdown too complex)", 20)},
		{lines: truncationLines, noteLines: wrapLines(wantTruncation, 20)},
	} {
		if len(tc.noteLines) < 2 || len(tc.lines) < len(tc.noteLines) {
			t.Fatalf("expected note to wrap to multiple lines at width 20: %q", tc.lines)
		}
		for i, noteLine := range tc.noteLines {
			if tc.lines[i] != noteLine {
				t.Fatalf("note line %d = %q, want %q", i, tc.lines[i], noteLine)
			}
			if ansi.StringWidth(tc.lines[i]) > 20 {
				t.Fatalf("note line exceeds width 20: %q", tc.lines[i])
			}
		}
	}
}

func TestTruncateDashboardMarkdownUsesRuneBoundaryAndNearbyNewline(t *testing.T) {
	if got, truncated := truncateDashboardMarkdown("1234", 4); got != "1234" || truncated {
		t.Fatalf("len==limit gave (%q, %t), want unchanged and not truncated", got, truncated)
	}
	if got, truncated := truncateDashboardMarkdown("12345", 4); got != "1234" || !truncated {
		t.Fatalf("len==limit+1 gave (%q, %t), want first four bytes and truncated", got, truncated)
	}
	const lastCompleteLine = "first line\nsecond line\n"
	withNewline := lastCompleteLine + "trailing bytes"
	got, truncated := truncateDashboardMarkdown(withNewline, len(lastCompleteLine)+4)
	if !truncated || got != lastCompleteLine {
		t.Fatalf("newline truncation = (%q, %t), want %q and true", got, truncated, lastCompleteLine)
	}

	const firstLine = "synthetic paragraph\n"
	input := firstLine + strings.Repeat("界", 8)
	got, truncated = truncateDashboardMarkdown(input, len(firstLine)+4)
	if !truncated || got != firstLine {
		t.Fatalf("truncated markdown = %q, truncated=%t, want %q and true", got, truncated, firstLine)
	}

	input = strings.Repeat("界", 4)
	got, truncated = truncateDashboardMarkdown(input, 4)
	if !truncated || got != "界" {
		t.Fatalf("rune-boundary markdown = %q, truncated=%t, want one complete rune and true", got, truncated)
	}
}

func TestDashboardMarkdownZoomTruncationNotice(t *testing.T) {
	raw := strings.Repeat("Synthetic paragraph with several ordinary words for linear rendering behavior.\n\n", 1400)
	if len(raw) < 100*1024 {
		t.Fatalf("test markdown is %d bytes, want at least 100 KiB", len(raw))
	}
	st := &tileRenderState{entry: catalog.DashboardTileEntry{
		ID: "synthetic-markdown",
		Tile: catalog.DashboardTile{
			Type: "markdown", Content: raw,
		},
	}}

	rendered := strings.Join(completeMarkdownTileForTest(t, st, 80, 6, true), "\n")
	rendered = ansi.Strip(rendered)
	lines := strings.Split(rendered, "\n")
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "markdown truncated (showing ") ||
		!strings.Contains(lines[0], "press o for the full tile") {
		t.Fatalf("zoomed markdown is missing the truncation note (rendered %d characters)", len(rendered))
	}
}

func TestDashboardMarkdownPreparationClippingIsNotSilent(t *testing.T) {
	raw := "intro\n\n" + strings.Repeat(" ", 22*1024) + "\n\nMISSING"
	for _, zoomed := range []bool{false, true} {
		t.Run(map[bool]string{false: "grid", true: "zoom"}[zoomed], func(t *testing.T) {
			st := &tileRenderState{entry: catalog.DashboardTileEntry{
				ID: "synthetic-markdown-preparation-clipping",
				Tile: catalog.DashboardTile{
					Type:    "markdown",
					Content: raw,
				},
			}}

			rendered := ansi.Strip(strings.Join(
				completeMarkdownTileForTest(t, st, 80, 8, zoomed), "\n",
			))
			cacheIndex := 0
			if zoomed {
				cacheIndex = 1
			}
			if !st.mdCaches[cacheIndex].key.truncated {
				t.Fatalf("prepared-prefix clipping was not recorded in the cache key: %+v",
					st.mdCaches[cacheIndex].key)
			}
			if !strings.Contains(rendered, "markdown truncated") {
				t.Fatalf("clipped content has no truncation note:\n%s", rendered)
			}
			if !strings.Contains(rendered, "intro") || strings.Contains(rendered, "MISSING") {
				t.Fatalf("clipped render did not retain only the visible prefix:\n%s", rendered)
			}
		})
	}
}

func TestDashboardDataURIImagesUseVisiblePlaceholders(t *testing.T) {
	raw := "# Synthetic report\n\n![Image](data:image/png;base64," + strings.Repeat("A", 8*1024) + ")"
	st := &tileRenderState{entry: catalog.DashboardTileEntry{
		ID: "synthetic-markdown-image",
		Tile: catalog.DashboardTile{
			Type: "markdown", Content: raw,
		},
	}}

	rendered := ansi.Strip(strings.Join(completeMarkdownTileForTest(t, st, 80, 6, true), "\n"))
	if !strings.Contains(rendered, "[image: Image]") {
		t.Fatalf("rendered Markdown does not show the image placeholder:\n%s", rendered)
	}
	if strings.Contains(rendered, "shown as plain text") {
		t.Fatalf("data-URI image caused the tile to fall back to plain text:\n%s", rendered)
	}
	if st.mdCaches[1].key.truncated || strings.Contains(st.mdCaches[1].key.input, "base64") {
		t.Fatalf("data-URI image was not replaced before truncation and caching: %+v", st.mdCaches[1].key)
	}

	oversized := &tileRenderState{entry: catalog.DashboardTileEntry{
		ID: "synthetic-markdown-oversized-image",
		Tile: catalog.DashboardTile{
			Type: "markdown",
			Content: "# Synthetic report\n\n![Image](data:image/png;base64," +
				strings.Repeat("A", 200*1024) + ")",
		},
	}}
	oversizedRendered := ansi.Strip(strings.Join(
		completeMarkdownTileForTest(t, oversized, 80, 6, true), "\n",
	))
	if !oversized.mdCaches[1].key.truncated ||
		!strings.Contains(oversizedRendered, "markdown truncated") ||
		strings.Contains(oversized.mdCaches[1].key.input, "base64") {
		t.Fatalf("image beyond scan bound was not safely reported as clipped: key=%+v\n%s",
			oversized.mdCaches[1].key, oversizedRendered)
	}

	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty alt", raw: "![ ](data:image/png;base64,abc)", want: "[image]"},
		{
			name: "http image unchanged",
			raw:  "![Image](https://example.invalid/image.png)",
			want: "![Image](https://example.invalid/image.png)",
		},
		{
			name: "data URI link unchanged",
			raw:  "[Image](data:image/png;base64,abc)",
			want: "[Image](data:image/png;base64,abc)",
		},
		{
			name: "angle destination with parentheses",
			raw:  "![a](<data:text/plain,a(b)c>)",
			want: "[image: a]",
		},
		{
			name: "balanced parentheses in plain destination",
			raw:  "![a](data:text/plain,a(b)c)",
			want: "[image: a]",
		},
		{
			name: "single-quoted title",
			raw:  "![a](data:image/png;base64,abc 'image title')",
			want: "[image: a]",
		},
		{
			name: "double-quoted title",
			raw:  `![a](data:image/png;base64,abc "image title")`,
			want: "[image: a]",
		},
		{
			name: "escaped image syntax unchanged",
			raw:  `\![a](data:image/png;base64,abc)`,
			want: `\![a](data:image/png;base64,abc)`,
		},
		{
			name: "reference image unchanged",
			raw:  "![a][image-ref]",
			want: "![a][image-ref]",
		},
		{
			name: "incomplete inline image unchanged",
			raw:  "![a](data:image/png;base64,abc",
			want: "![a](data:image/png;base64,abc",
		},
		{
			name: "trailing exclamation unchanged",
			raw:  "!",
			want: "!",
		},
		{
			name: "incomplete image opener unchanged",
			raw:  "![a](",
			want: "![a](",
		},
		{
			name: "unterminated alt unchanged",
			raw:  "![a",
			want: "![a",
		},
		{
			name: "inline image after a non-image opener",
			raw:  "![a]![b](data:image/png;base64,abc)",
			want: "![a][image: b]",
		},
		{
			name: "alt without a destination unchanged",
			raw:  "![a]",
			want: "![a]",
		},
		{
			name: "unterminated angle destination unchanged",
			raw:  "![a](<data:text/plain,a(b)c)",
			want: "![a](<data:text/plain,a(b)c)",
		},
		{
			name: "unterminated title unchanged",
			raw:  `![a](data:image/png;base64,abc "image title`,
			want: `![a](data:image/png;base64,abc "image title`,
		},
		{
			name: "trailing destination whitespace unchanged",
			raw:  "![a](data:image/png;base64,abc ",
			want: "![a](data:image/png;base64,abc ",
		},
		{
			name: "data URI syntax inside fenced code is also replaced",
			raw:  "```\n![Image](data:image/png;base64,abc)\n```",
			want: "```\n[image: Image]\n```",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := replaceDashboardDataURIImages(tt.raw); got != tt.want {
				t.Fatalf("replaceDashboardDataURIImages() = %q, want %q", got, tt.want)
			}
		})
	}
	escaped := replaceDashboardDataURIImages(
		"![A \\[bold\\] *name* _value_ `code` \\\\path](data:image/png;base64,abc)",
	)
	for _, token := range []string{`\[`, `\]`, `\*`, `\_`, "\\`", `\\`} {
		if !strings.Contains(escaped, token) {
			t.Errorf("escaped image alt %q does not protect %q", escaped, token)
		}
	}
}

func TestDashboardInlineImageParserReportsFurthestScan(t *testing.T) {
	for _, raw := range []string{
		"![a](<data:text/plain,unclosed",
		"![a](data:x(",
	} {
		_, _, _, scannedTo, ok := parseDashboardInlineImage(raw, 0)
		if ok || scannedTo != len(raw) {
			t.Errorf("incomplete candidate scan ended at %d of %d bytes (complete=%t)",
				scannedTo, len(raw), ok)
		}
	}
}

func TestDashboardMalformedImageRecoversAtParagraphBoundary(t *testing.T) {
	const trailing = "synthetic prose after image"
	image := "![Image](data:image/png;base64," + strings.Repeat("A", 200*1024) + ")"
	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "LF blank line",
			raw:  "![unfinished alt\n\n" + image + "\n\n" + trailing,
			want: "![unfinished alt\n\n[image: Image]\n\n" + trailing,
		},
		{
			name: "LF blank line with whitespace",
			raw:  "![unfinished alt\n \t\n" + image + "\n\n" + trailing,
			want: "![unfinished alt\n \t\n[image: Image]\n\n" + trailing,
		},
		{
			name: "CRLF blank line with whitespace",
			raw:  "![unfinished alt\r\n \t\r\n" + image + "\r\n\r\n" + trailing,
			want: "![unfinished alt\r\n \t\r\n[image: Image]\r\n\r\n" + trailing,
		},
		{
			name: "single newline continues inline alt",
			raw:  "![alt\ncontinues](data:image/png;base64,abc)",
			want: "[image: alt continues]",
		},
		{
			name: "single trailing newline is not a paragraph break",
			raw:  "![unfinished alt\n",
			want: "![unfinished alt\n",
		},
		{
			name: "paragraph break after continued alt text",
			raw:  "![unfinished alt\ncontinued text\n\n" + image + "\n\n" + trailing,
			want: "![unfinished alt\ncontinued text\n\n[image: Image]\n\n" + trailing,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := replaceDashboardDataURIImages(tc.raw); got != tc.want {
				t.Fatalf("replaceDashboardDataURIImages() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDashboardMarkdownParagraphBreakDetection(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
		want bool
	}{
		{name: "LF blank line", text: "\n\n", want: true},
		{name: "LF blank line with spaces and tabs", text: "\n \t\n", want: true},
		{name: "CRLF blank line", text: "\r\n\r\n", want: true},
		{name: "CRLF blank line with whitespace", text: "\r\n \t\r\n", want: true},
		{name: "single LF", text: "\ntext"},
		{name: "single CRLF", text: "\r\ntext"},
		{name: "whitespace before text", text: "\n \ttext"},
		{name: "trailing newline", text: "\n"},
		{name: "trailing whitespace", text: "\n \t"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := dashboardMarkdownParagraphBreakAt(tc.text, 0); got != tc.want {
				t.Fatalf("dashboardMarkdownParagraphBreakAt(%q) = %t, want %t",
					tc.text, got, tc.want)
			}
		})
	}
}

func TestDashboardMarkdownTextAfterLargeDataURIImageSurvivesTruncation(t *testing.T) {
	const marker = "synthetic text immediately after image"
	raw := "# Synthetic report\n\n![Image](data:image/png;base64," +
		strings.Repeat("A", 16*1024+512) + ")\n\n" + marker + "\n\n" +
		strings.Repeat("ordinary paragraph words remain within the zoom budget\n\n", 400)
	st := &tileRenderState{entry: catalog.DashboardTileEntry{
		ID: "synthetic-markdown-truncated-image",
		Tile: catalog.DashboardTile{
			Type: "markdown", Content: raw,
		},
	}}

	rendered := ansi.Strip(strings.Join(completeMarkdownTileForTest(t, st, 80, 6, true), "\n"))
	key := st.mdCaches[1].key
	if !key.truncated {
		t.Fatal("prepared input was not truncated")
	}
	if key.originalBytes != len(raw) || len(key.input) >= key.originalBytes {
		t.Fatalf("truncation sizes are not prepared/original byte counts: kept=%d original=%d want original=%d",
			len(key.input), key.originalBytes, len(raw))
	}
	if strings.Contains(key.input, "base64") || !strings.Contains(key.input, marker) ||
		!strings.Contains(rendered, marker) {
		t.Fatalf("large image consumed the budget before following text: key=%+v\n%s", key, rendered)
	}
	wantNotice := fmt.Sprintf("showing %d of %d KB", markdownKilobytes(len(key.input)), markdownKilobytes(len(raw)))
	if !strings.Contains(rendered, wantNotice) {
		t.Fatalf("truncation notice %q does not report prepared/original sizes:\n%s", wantNotice, rendered)
	}
}

func TestDashboardDataURIImagePreparationCachesByRawMarkdown(t *testing.T) {
	originalPreparer := dashboardMarkdownImagePreparer
	t.Cleanup(func() {
		dashboardMarkdownImagePreparer = originalPreparer
	})
	calls := 0
	dashboardMarkdownImagePreparer = func(raw string, _ int) dashboardMarkdownPreparation {
		calls++
		return dashboardMarkdownPreparation{text: replaceDashboardDataURIImages(raw)}
	}
	raw := "# Synthetic\n\n![Image](data:image/png;base64,abc)"
	st := &tileRenderState{entry: catalog.DashboardTileEntry{
		ID:   "synthetic-markdown-image-cache",
		Tile: catalog.DashboardTile{Type: "markdown", Content: raw},
	}}

	renderMarkdownTile(st, 80, 8, false)
	renderMarkdownTile(st, 80, 8, false)
	if calls != 1 {
		t.Fatalf("unchanged markdown was prepared %d times, want once", calls)
	}
	if st.mdPreparedRaw != raw || !strings.Contains(st.mdPreparedText, "[image: Image]") {
		t.Fatalf("prepared markdown cache is not keyed to raw content: raw=%q prepared=%q", st.mdPreparedRaw, st.mdPreparedText)
	}

	st.entry.Tile.Content = raw + "\nchanged"
	renderMarkdownTile(st, 80, 8, false)
	if calls != 2 {
		t.Fatalf("changed markdown was prepared %d times, want once more", calls)
	}
	if st.mdPreparedRaw != st.entry.Tile.Content {
		t.Fatalf("changed raw markdown did not replace the cache key: %q", st.mdPreparedRaw)
	}
}

func TestDashboardMarkdownImagePreparationIsBounded(t *testing.T) {
	const rawBytes = 1 << 20
	raw := strings.Repeat("x", rawBytes)
	state := &tileRenderState{entry: catalog.DashboardTileEntry{
		ID:   "synthetic-markdown-preparation-bound",
		Tile: catalog.DashboardTile{Type: "markdown", Content: raw},
	}}

	renderMarkdownTile(state, 80, 10, true)

	const preparationSlack = 1024
	maxPrepared := maxZoomMarkdownBytes + preparationSlack
	if got := len(state.mdPreparedText); got > maxPrepared {
		t.Fatalf("prepared %d bytes, want no more than render limit plus slack (%d)",
			got, maxPrepared)
	}
	if got := state.mdRequested[1].originalBytes; got != len(raw) {
		t.Fatalf("reported original byte count = %d, want %d", got, len(raw))
	}
	if !state.mdPreparedClipped {
		t.Fatal("preparation did not record that source bytes were clipped")
	}
}

func TestDashboardDataURIImagePreparationBoundsScannerInput(t *testing.T) {
	const inputLimit = 16 * 1024
	scanLimit := inputLimit + markdownImagePreparationSlackBytes
	for _, tc := range []struct {
		name      string
		candidate string
	}{
		{name: "angle", candidate: "![a](<data:"},
		{name: "balanced", candidate: "![a](data:x("},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := repeatedMarkdownCandidate(1<<20, tc.candidate)
			prepared := prepareDashboardMarkdownImages(raw, inputLimit)
			if !prepared.clipped {
				t.Fatal("one-megabyte source was not marked clipped")
			}
			if len(prepared.text) > scanLimit {
				t.Fatalf("prepared %d bytes, want at most %d", len(prepared.text), scanLimit)
			}
			if prepared.bytesVisited > scanLimit {
				t.Fatalf("scanner visited %d bytes, want at most %d", prepared.bytesVisited, scanLimit)
			}
			if prepared.bytesVisited != scanLimit {
				t.Fatalf("scanner visited %d bytes, want exactly the scan bound %d",
					prepared.bytesVisited, scanLimit)
			}
		})
	}

	raw := strings.Repeat("x", scanLimit-1) + "界tail"
	prepared := prepareDashboardMarkdownImages(raw, inputLimit)
	if !utf8.ValidString(prepared.text) {
		t.Fatal("bounded preparation split a UTF-8 rune")
	}
	if len(prepared.text) != scanLimit-1 || prepared.bytesVisited != scanLimit-1 {
		t.Fatalf("rune-aligned scan = (%d output, %d visited), want %d",
			len(prepared.text), prepared.bytesVisited, scanLimit-1)
	}
}

func TestDashboardMarkdownPreparationHandlesZeroLimit(t *testing.T) {
	for _, raw := range []string{"", "ordinary text", "\x80x"} {
		prepared := rewriteDashboardDataURIImagesWithStats(raw, 0)
		if prepared.text != "" || prepared.bytesVisited != 0 ||
			prepared.clipped != (raw != "") {
			t.Errorf("zero-limit preparation of %q = %+v", raw, prepared)
		}
	}
}

func TestDashboardDataURIImagePreparationVisitsLinearly(t *testing.T) {
	for _, tc := range []struct {
		name      string
		candidate string
	}{
		{name: "angle", candidate: "![a](<data:"},
		{name: "balanced", candidate: "![a](data:x("},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, size := range []int{64 << 10, 1 << 20} {
				input := repeatedMarkdownCandidate(size, tc.candidate)
				prepared := rewriteDashboardDataURIImagesWithStats(input, len(input))
				if prepared.bytesVisited > 4*len(input) {
					t.Errorf("%d-byte malformed input visited %d bytes, want at most %d",
						len(input), prepared.bytesVisited, 4*len(input))
				}
				if prepared.bytesVisited != len(input) {
					t.Errorf("%d-byte malformed input visited %d bytes, want exactly %d",
						len(input), prepared.bytesVisited, len(input))
				}

				prefix := "ordinary prefix "
				input = prefix + repeatedMarkdownCandidate(size-len(prefix), tc.candidate)
				prepared = rewriteDashboardDataURIImagesWithStats(input, len(input))
				if prepared.bytesVisited != len(input) {
					t.Errorf("prefixed %d-byte malformed input visited %d bytes, want exactly %d",
						len(input), prepared.bytesVisited, len(input))
				}
			}
		})
	}
}

func TestDashboardMarkdownPreparationCountsEscapedScanWork(t *testing.T) {
	raw := `\![a](data:x)`
	prepared := rewriteDashboardDataURIImagesWithStats(raw, len(raw))
	if prepared.text != raw {
		t.Fatalf("escaped inline image changed from %q to %q", raw, prepared.text)
	}
	if prepared.bytesVisited != len(raw)+1 {
		t.Fatalf("escaped image preparation visited %d bytes, want %d",
			prepared.bytesVisited, len(raw)+1)
	}
}

func TestDashboardMarkdownPreparationStopsAfterOutputCap(t *testing.T) {
	const rawImage = "![***](data:x)"
	const placeholder = `[image: \*\*\*]`
	limit := len(placeholder)
	raw := rawImage + "![a](<data:unfinished"
	prepared := rewriteDashboardDataURIImagesWithStats(raw, limit)
	if prepared.text != placeholder || !prepared.clipped {
		t.Fatalf("output-cap preparation = %+v, want placeholder and clipped input", prepared)
	}
	if prepared.bytesVisited != len(rawImage) {
		t.Fatalf("scanner visited %d bytes after filling output cap, want %d",
			prepared.bytesVisited, len(rawImage))
	}
}

var dashboardMarkdownImagePreparationBenchmarkSink string

func BenchmarkDashboardDataURIImagePreparation(b *testing.B) {
	for _, tc := range []struct {
		name      string
		candidate string
	}{
		{name: "angle", candidate: "![a](<data:"},
		{name: "balanced", candidate: "![a](data:x("},
	} {
		b.Run(tc.name, func(b *testing.B) {
			for _, size := range []int{64 << 10, 1 << 20} {
				input := repeatedMarkdownCandidate(size, tc.candidate)
				b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
					b.SetBytes(int64(len(input)))
					for b.Loop() {
						dashboardMarkdownImagePreparationBenchmarkSink = replaceDashboardDataURIImages(input)
					}
				})
			}
		})
	}
}

func repeatedMarkdownCandidate(size int, candidate string) string {
	var input strings.Builder
	input.Grow(size)
	for input.Len() < size {
		input.WriteString(candidate[:min(len(candidate), size-input.Len())])
	}
	return input.String()
}

func TestDashboardMarkdownZoomDoesNotReuseGridRender(t *testing.T) {
	const zoomTail = "synthetic zoom-only tail marker"
	raw := strings.Repeat("Synthetic grid paragraph with several ordinary words.\n", 180) + zoomTail
	st := &tileRenderState{entry: catalog.DashboardTileEntry{
		ID: "synthetic-markdown",
		Tile: catalog.DashboardTile{
			Type: "markdown", Content: raw,
		},
	}}

	grid := strings.Join(completeMarkdownTileForTest(t, st, 80, 6, false), "\n")
	if strings.Contains(grid, zoomTail) {
		t.Fatalf("grid render unexpectedly contains its tail marker:\n%s", grid)
	}
	if !st.mdCaches[0].valid || st.mdCaches[0].key.width != 80 || st.mdCaches[0].key.zoomed {
		t.Fatalf("grid render was not stored in the grid cache: %+v", st.mdCaches[0])
	}
	if strings.Contains(st.mdCaches[0].key.input, zoomTail) || strings.Contains(st.mdCaches[0].rendered, zoomTail) {
		t.Fatal("grid cache unexpectedly contains content beyond its input cap")
	}
	zoom := ansi.Strip(strings.Join(completeMarkdownTileForTest(t, st, 80, 6, true), "\n"))
	if !strings.Contains(zoom, zoomTail) {
		t.Fatalf("zoom reused the capped grid render and lost its tail marker (rendered %d characters)", len(zoom))
	}
	if !st.mdCaches[1].valid || st.mdCaches[1].key.width != 80 || !st.mdCaches[1].key.zoomed {
		t.Fatalf("zoom render was not stored in the zoom cache: %+v", st.mdCaches[1])
	}
}

func TestVulnerabilityMarkdownComplexFallbackUsesSafeText(t *testing.T) {
	raw := strings.Repeat("> ", 9) + "synthetic\x00description"
	lines := renderMarkdown(raw, 40)
	if len(lines) < 2 {
		t.Fatalf("complex fallback lines = %q, want note and body", lines)
	}
	if !strings.Contains(ansi.Strip(lines[0]), "shown as plain text (markdown too complex)") {
		t.Fatalf("complex fallback note missing: %q", lines[0])
	}
	if !strings.Contains(ansi.Strip(strings.Join(lines, "\n")), "␀") {
		t.Fatalf("plain-text fallback did not sanitize the control character: %q", lines)
	}
	want := strings.Split(wrap(catalog.SafeText(raw), 40), "\n")
	got := strings.Split(ansi.Strip(strings.Join(lines[1:], "\n")), "\n")
	if len(got) != len(want) {
		t.Fatalf("plain fallback has %d lines, want %d: %q", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != " "+want[i] {
			t.Errorf("plain fallback line %d = %q, want sanitized line %q", i, got[i], want[i])
		}
	}
}

func TestDashboardMarkdownStaleResultAfterDocumentReloadIsIgnored(t *testing.T) {
	st := &tileRenderState{entry: catalog.DashboardTileEntry{
		ID: "synthetic-markdown",
		Tile: catalog.DashboardTile{
			Type: "markdown", Content: "Synthetic normal markdown.",
		},
	}}
	v := newMarkdownTileTestView(st, false)
	renderMarkdownTile(st, 80, 6, false)
	result := markdownResultForTest(t, v.drainMarkdownJobs())

	generation := v.documentGeneration
	v.loadDocument()
	if v.documentGeneration <= generation {
		t.Fatalf("document generation after reload = %d, want greater than %d",
			v.documentGeneration, generation)
	}
	v.Update(result)
	if st.mdCaches[0].valid {
		t.Fatal("markdown result from the previous document was cached")
	}
	if len(st.mdInFlight) != 0 {
		t.Fatalf("stale in-flight job was not cleared: %+v", st.mdInFlight)
	}
}

func TestDashboardMarkdownViewOnlyJobDrainsOnSpinnerUpdate(t *testing.T) {
	initialSpinner := theme.Spin()
	t.Cleanup(func() {
		for theme.Spin() != initialSpinner {
			theme.Tick()
		}
	})

	doc := syntheticDashboardDoc(t, 1)
	entry := doc.Tiles["1"]
	entry.Type = "markdown"
	entry.Content = "Synthetic markdown queued by View."
	doc.Tiles["1"] = entry

	v := newDashboardView(&dataSource{}, "dashboard-synthetic-markdown", "Synthetic markdown", nil, catalog.DefaultTimeframe)
	v.doc = doc
	v.markdownStyle = glamourMarkdownStyle()
	v.buildTiles()
	v.View(80, 24)
	if v.tiles[0].mdPending[0] == nil {
		t.Fatal("View did not register a pending markdown job")
	}
	if !v.Busy() {
		t.Fatal("pending markdown job did not make the dashboard busy")
	}

	a := &app{stack: []viewModel{v}, spinning: true}
	cmd := a.dispatch(spinnerTickMsg{})
	if cmd == nil {
		t.Fatal("spinner update did not return commands")
	}
	if v.tiles[0].mdPending[0] != nil || len(v.tiles[0].mdInFlight) != 1 {
		t.Fatalf("spinner update did not drain the View-only job: pending=%v in-flight=%v",
			v.tiles[0].mdPending[0], v.tiles[0].mdInFlight)
	}
	if !v.Busy() {
		t.Fatal("in-flight markdown job did not keep the dashboard busy")
	}
}

func TestDashboardMarkdownResultRoutesToCoveredView(t *testing.T) {
	st := &tileRenderState{entry: catalog.DashboardTileEntry{
		ID: "synthetic-markdown",
		Tile: catalog.DashboardTile{
			Type: "markdown", Content: "Synthetic markdown rendered off-update.",
		},
	}}
	v := newMarkdownTileTestView(st, false)
	renderMarkdownTile(st, 80, 6, false)
	result := markdownResultForTest(t, v.drainMarkdownJobs())

	a := &app{stack: []viewModel{v, newHomeView(v.ds, v.tf)}}
	a.dispatch(result)
	if !st.mdCaches[0].valid {
		t.Fatal("markdown result was not routed to the covered dashboard")
	}
	if len(st.mdInFlight) != 0 {
		t.Fatalf("routed markdown job remained in flight: %+v", st.mdInFlight)
	}
}

func TestDashboardMarkdownReplayDoesNotReleaseAnotherRenderSlot(t *testing.T) {
	v := newMarkdownDashboardViewForTest(t, 4)
	v.View(80, 24)
	initial := v.Update(spinnerTickMsg{})
	results := markdownRenderMessagesForTest(t, initial)
	if len(results) != maxConcurrentMarkdownRenders {
		t.Fatalf("initial Markdown renders = %d, want %d",
			len(results), maxConcurrentMarkdownRenders)
	}
	if results[0].dispatchID == 0 || results[1].dispatchID <= results[0].dispatchID {
		t.Fatalf("Markdown dispatch IDs = %d, %d; want nonzero unique increasing IDs",
			results[0].dispatchID, results[1].dispatchID)
	}
	if v.tiles[3].mdPending[0] == nil {
		t.Fatal("fourth Markdown render was not held pending behind the concurrency limit")
	}

	next := v.Update(results[0])
	if next == nil || v.markdownInFlight != maxConcurrentMarkdownRenders {
		t.Fatalf("first completion did not dispatch one replacement render: cmd=%v in-flight=%d",
			next != nil, v.markdownInFlight)
	}
	if v.tiles[3].mdPending[0] == nil {
		t.Fatal("third render did not leave the fourth render pending")
	}

	replay := v.Update(results[0])
	if replay != nil {
		t.Fatal("replayed completion dispatched another render")
	}
	if v.markdownInFlight != maxConcurrentMarkdownRenders {
		t.Fatalf("replayed completion changed in-flight count to %d, want %d",
			v.markdownInFlight, maxConcurrentMarkdownRenders)
	}
	if v.tiles[3].mdPending[0] == nil {
		t.Fatal("replayed completion consumed the pending fourth render")
	}
}

func TestDashboardMarkdownStaleWidthResultQueuesCurrentRender(t *testing.T) {
	st := &tileRenderState{entry: catalog.DashboardTileEntry{
		ID: "synthetic-markdown",
		Tile: catalog.DashboardTile{
			Type: "markdown", Content: "Synthetic markdown.",
		},
	}}
	v := newMarkdownTileTestView(st, false)
	renderMarkdownTile(st, 80, 6, false)
	staleResult := markdownResultForTest(t, v.drainMarkdownJobs())
	renderMarkdownTile(st, 60, 6, false)

	a := &app{stack: []viewModel{v, newHomeView(v.ds, v.tf)}}
	cmd := a.dispatch(staleResult)
	if cmd == nil {
		t.Fatal("stale result update did not return the current-width render command")
	}
	driveGalleryAppCmd(a, cmd)
	if !st.mdCaches[0].valid || st.mdCaches[0].key.width != 60 {
		t.Fatalf("current-width render was not cached after stale result: %+v", st.mdCaches[0])
	}
}

func TestDashboardMarkdownResultRejectsOutOfRangeTileIndices(t *testing.T) {
	st := &tileRenderState{entry: catalog.DashboardTileEntry{
		ID: "synthetic-markdown",
		Tile: catalog.DashboardTile{
			Type: "markdown", Content: "Synthetic markdown.",
		},
	}}
	v := newMarkdownTileTestView(st, false)
	for _, index := range []int{-1, len(v.tiles)} {
		v.Update(markdownRenderMsg{
			view:               v,
			documentGeneration: v.documentGeneration,
			tileIndex:          index,
		})
	}
	if v.markdownInFlight != 0 {
		t.Fatalf("untracked render results changed the in-flight count: %d", v.markdownInFlight)
	}
	if st.mdCaches[0].valid {
		t.Fatal("out-of-range markdown result was cached")
	}
}

func TestDashboardMarkdownDefaultsToLightStyle(t *testing.T) {
	st := &tileRenderState{entry: catalog.DashboardTileEntry{
		ID: "synthetic-markdown",
		Tile: catalog.DashboardTile{
			Type: "markdown", Content: "Synthetic markdown.",
		},
	}}
	renderMarkdownTile(st, 80, 6, false)
	if st.mdRequested[0].style != "light" {
		t.Fatalf("default markdown style = %q, want light", st.mdRequested[0].style)
	}
}

func TestDashboardMarkdownResultDoesNotResumeInactiveGeneration(t *testing.T) {
	for _, state := range []string{"suspended", "cancelled"} {
		t.Run(state, func(t *testing.T) {
			var calls []string
			ds := &dataSource{runFn: func(query string) ([]map[string]any, error) {
				calls = append(calls, query)
				return []map[string]any{{"option": "synthetic"}}, nil
			}}
			doc := syntheticDashboardDoc(t, 2)
			markdown := doc.Tiles["1"]
			markdown.Type = "markdown"
			markdown.Content = "Synthetic markdown queued before suspension."
			doc.Tiles["1"] = markdown
			doc.Variables = []catalog.DashboardVariable{{
				Key:   "SyntheticOptions",
				Type:  "query",
				Input: "fetch spans | fields option",
			}}

			v := newDashboardView(ds, "dashboard-synthetic-inactive-markdown", "Synthetic", nil, catalog.DefaultTimeframe)
			v.doc = doc
			v.markdownStyle = glamourMarkdownStyle()
			v.documentGeneration = 1
			v.buildTiles()
			v.initVariables()
			v.beginGeneration()
			t.Cleanup(func() {
				if v.generationCancel != nil {
					v.generationCancel()
				}
				if v.viewCancel != nil {
					v.viewCancel()
				}
			})

			v.View(80, 24)
			renderCmd := v.Update(spinnerTickMsg{})
			result := markdownResultForTest(t, renderCmd)
			if len(v.tiles[0].mdInFlight) != 1 {
				t.Fatalf("markdown render was not in flight before navigation: %+v", v.tiles[0].mdInFlight)
			}
			renderMarkdownTile(v.tiles[0], 60, 6, false)
			pendingRender := v.tiles[0].mdPending[0]
			if pendingRender == nil {
				t.Fatal("width change did not queue a second markdown render")
			}

			generationCtx := v.generationCtx
			if state == "suspended" {
				v.Suspend()
			} else {
				v.generationCancel()
			}

			a := &app{ds: ds, stack: []viewModel{v}}
			cmd := a.dispatch(result)
			if cmd != nil {
				driveGalleryAppCmd(a, cmd)
			}
			if cmd != nil {
				t.Error("inactive dashboard returned a command")
			}
			if len(calls) != 0 {
				t.Errorf("inactive dashboard executed %d background queries: %v", len(calls), calls)
			}
			if len(v.tiles[0].mdInFlight) != 0 {
				t.Errorf("markdown in-flight bookkeeping was not cleared: %+v", v.tiles[0].mdInFlight)
			}
			if v.tiles[0].mdPending[0] != pendingRender {
				t.Error("inactive dashboard drained a pending markdown render")
			}

			if state == "suspended" {
				if !v.suspended {
					t.Error("markdown result resumed the suspended dashboard")
				}
			} else {
				if v.suspended || v.generationCtx != generationCtx || generationCtx.Err() == nil {
					t.Error("markdown result resumed the cancelled dashboard generation")
				}
			}
		})
	}
}

func TestSuspendedDashboardDoesNotDrainMarkdownOnDataMessage(t *testing.T) {
	initialSpinner := theme.Spin()
	t.Cleanup(func() {
		for theme.Spin() != initialSpinner {
			theme.Tick()
		}
	})

	v := newMarkdownDashboardViewForTest(t, 3)
	a := &app{
		ds:     v.ds,
		stack:  []viewModel{newHomeView(v.ds, v.tf), v},
		width:  80,
		height: 24,
	}
	_ = v.View(80, 24)
	_, renderCmd := a.Update(spinnerTickMsg{})
	if got := len(v.tiles[0].mdInFlight) + len(v.tiles[1].mdInFlight); got != 2 {
		t.Fatalf("renders in flight before navigation = %d, want 2", got)
	}
	pending := v.tiles[2].mdPending[0]
	if pending == nil {
		t.Fatal("the third Markdown tile did not remain pending behind the render limit")
	}

	_, escCmd := a.Update(key("esc"))
	if escCmd != nil {
		t.Fatal("leaving the dashboard returned a command")
	}
	if !v.suspended {
		t.Fatal("Escape did not suspend the dashboard")
	}

	driveGalleryAppCmd(a, renderCmd)
	if v.markdownInFlight != 0 {
		t.Fatalf("completed suspended renders left view-level bookkeeping at %d", v.markdownInFlight)
	}
	for index, st := range v.tiles {
		if len(st.mdInFlight) != 0 {
			t.Errorf("tile %d retained in-flight Markdown work: %+v", index, st.mdInFlight)
		}
		if index < 2 && !st.mdCaches[0].valid {
			t.Errorf("tile %d did not warm its Markdown cache while suspended", index)
		}
	}

	cmd := a.dispatch(dataMsg{seq: v.seq, owner: &homeView{}})
	if cmd != nil {
		t.Fatal("unrelated data message returned a command for the suspended dashboard")
	}
	if !v.suspended {
		t.Fatal("unrelated data message resumed the dashboard")
	}
	if v.markdownInFlight != 0 {
		t.Fatalf("unrelated data started Markdown renders: %d in flight", v.markdownInFlight)
	}
	for index, st := range v.tiles {
		if len(st.mdInFlight) != 0 {
			t.Errorf("tile %d started Markdown work after unrelated data: in-flight=%v",
				index, st.mdInFlight)
		}
		if index == 2 && st.mdPending[0] != pending {
			t.Errorf("suspended dashboard drained the remaining pending job: got %v, want %v",
				st.mdPending[0], pending)
		}
		if index < 2 && (st.mdPending[0] != nil || st.mdPending[1] != nil) {
			t.Errorf("tile %d scheduled Markdown work after unrelated data: pending=%v",
				index, st.mdPending)
		}
	}
}

func TestDashboardMarkdownRenderPanicFallsBackAndFreesSlot(t *testing.T) {
	originalRenderer := renderMarkdownForTile
	renderMarkdownForTile = func(string, int, string) (string, error) {
		panic("synthetic renderer panic")
	}
	t.Cleanup(func() {
		renderMarkdownForTile = originalRenderer
	})

	v := newMarkdownDashboardViewForTest(t, 1)
	a := &app{ds: v.ds, stack: []viewModel{v}}
	v.View(80, 24)
	cmd := v.Update(spinnerTickMsg{})
	if len(v.tiles[0].mdInFlight) != 1 {
		t.Fatalf("renderer was not in flight before panic: %+v", v.tiles[0].mdInFlight)
	}
	driveGalleryAppCmd(a, cmd)

	st := v.tiles[0]
	if len(st.mdInFlight) != 0 {
		t.Fatalf("panic did not free the tile's render slot: %+v", st.mdInFlight)
	}
	if v.markdownInFlight != 0 {
		t.Fatalf("panic did not free the view's render slot: %d", v.markdownInFlight)
	}
	if !st.mdCaches[0].valid ||
		!strings.Contains(st.mdCaches[0].rendered, "synthetic-markdown-output-1") {
		t.Fatalf("panic fallback was not cached as plain text: %+v", st.mdCaches[0])
	}
	want := wrap(catalog.SafeText(st.mdRequested[0].input), st.mdRequested[0].width)
	if st.mdCaches[0].rendered != want {
		t.Fatalf("panic cache = %q, want plain-text fallback %q", st.mdCaches[0].rendered, want)
	}
	if a.top() != v {
		t.Fatal("app stopped routing messages to the dashboard after a renderer panic")
	}
	if _, cmd := a.Update(statusMsg{text: "synthetic app remains alive"}); cmd != nil {
		t.Fatalf("app returned an unexpected command after the panic: %v", cmd)
	}
}

func TestDashboardMarkdownInFlightCountSurvivesDocumentReplacement(t *testing.T) {
	v := newMarkdownDashboardViewForTest(t, 3)
	_ = v.View(80, 24)
	oldRenderCmd := v.finishUpdate(nil)
	if v.markdownInFlight != maxConcurrentMarkdownRenders {
		t.Fatalf("initial in-flight Markdown renders = %d, want %d",
			v.markdownInFlight, maxConcurrentMarkdownRenders)
	}
	oldGeneration := v.documentGeneration

	tiles := make(map[string]any, 3)
	layouts := make(map[string]any, 3)
	for index := 1; index <= 3; index++ {
		id := fmt.Sprint(index)
		tiles[id] = map[string]any{
			"type": "markdown", "title": "Synthetic replacement",
			"content": "replacement-markdown-" + id,
		}
		layouts[id] = map[string]any{"x": 0, "y": index - 1, "w": 24, "h": 1}
	}
	raw, err := json.Marshal(map[string]any{
		"version": 21,
		"tiles":   tiles,
		"layouts": layouts,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = v.loadDocument()
	reloadCmd := v.Update(dataMsg{
		owner: dashDocOwner{v: v},
		seq:   v.seq,
		records: []map[string]any{{
			"id": v.id, "name": v.name, "content": string(raw),
		}},
	})
	if v.documentGeneration <= oldGeneration {
		t.Fatalf("document generation after reload = %d, want greater than %d",
			v.documentGeneration, oldGeneration)
	}
	if v.docErr != nil || len(v.tiles) != 3 || !v.hasMarkdownTiles {
		t.Fatalf("document reload did not build three Markdown tiles: err=%v tiles=%d hasMarkdown=%t",
			v.docErr, len(v.tiles), v.hasMarkdownTiles)
	}
	if reloadCmd != nil {
		t.Fatal("document replacement dispatched new renders while both old renders were in flight")
	}
	if v.markdownInFlight != maxConcurrentMarkdownRenders || !v.Busy() {
		t.Fatalf("replaced dashboard lost old in-flight accounting: count=%d busy=%t",
			v.markdownInFlight, v.Busy())
	}

	oldResults := markdownRenderMessagesForTest(t, oldRenderCmd)
	if len(oldResults) != maxConcurrentMarkdownRenders {
		t.Fatalf("completed old render results = %d, want %d", len(oldResults), maxConcurrentMarkdownRenders)
	}
	if v.markdownInFlight != maxConcurrentMarkdownRenders {
		t.Fatalf("render execution changed bookkeeping before results were handled: %d",
			v.markdownInFlight)
	}
	a := &app{ds: v.ds, stack: []viewModel{v}}
	next := a.dispatch(oldResults[0])
	if next == nil {
		t.Fatal("returning one old render did not free a slot for the replacement document")
	}
	if v.markdownInFlight != maxConcurrentMarkdownRenders {
		t.Fatalf("replacement dispatch exceeded or underused the render limit: %d",
			v.markdownInFlight)
	}
}

func TestDashboardMarkdownPrimingSkipsNonMarkdownTiles(t *testing.T) {
	t.Run("markdown-free dashboard", func(t *testing.T) {
		v := newDashboardView(&dataSource{}, "dashboard-synthetic-no-markdown", "Synthetic", nil, catalog.DefaultTimeframe)
		v.doc = syntheticDashboardDoc(t, 2)
		v.buildTiles()
		v.width, v.height = 80, 24
		if v.hasMarkdownTiles {
			t.Fatal("data-only dashboard was marked as containing Markdown")
		}
		if cmd := v.finishUpdate(nil); cmd != nil {
			t.Fatal("data-only dashboard returned a Markdown command")
		}
		if v.tileRangeCache.valid {
			t.Fatal("data-only dashboard primed its tile-range cache")
		}
	})

	t.Run("zoom focused on data tile", func(t *testing.T) {
		doc := syntheticDashboardDoc(t, 2)
		markdown := doc.Tiles["2"]
		markdown.Type = "markdown"
		markdown.Content = "Synthetic markdown not in focus."
		doc.Tiles["2"] = markdown
		v := newDashboardView(&dataSource{}, "dashboard-synthetic-mixed-tiles", "Synthetic", nil, catalog.DefaultTimeframe)
		v.doc = doc
		v.buildTiles()
		v.width, v.height = 80, 24
		v.zoomed = true
		v.focus = 0
		v.zoomScroll = 99
		if !v.hasMarkdownTiles {
			t.Fatal("mixed dashboard was not marked as containing Markdown")
		}

		v.primeMarkdownJobsForCurrentScreen()
		if v.zoomScroll != 99 {
			t.Fatalf("priming changed zoom scroll for a data tile: %d", v.zoomScroll)
		}
		for index, st := range v.tiles {
			if st.mdRequested != ([2]markdownRenderCacheKey{}) || st.mdPending[0] != nil || st.mdPending[1] != nil {
				t.Errorf("priming requested Markdown work for tile %d: requested=%+v pending=%v",
					index, st.mdRequested, st.mdPending)
			}
		}
	})
}

func TestDashboardMarkdownFinishUpdateUsesViewCacheKeys(t *testing.T) {
	for _, zoomed := range []bool{false, true} {
		t.Run(fmt.Sprintf("zoomed=%t", zoomed), func(t *testing.T) {
			v := newMarkdownDashboardViewForTest(t, 1)
			v.zoomed = zoomed
			v.View(80, 24)

			cacheIndex := 0
			if zoomed {
				cacheIndex = 1
			}
			st := v.tiles[0]
			want := st.mdRequested[cacheIndex]
			st.mdPending[cacheIndex] = nil
			v.invalidateTileRangeCache()

			if cmd := v.finishUpdate(nil); cmd == nil {
				t.Fatal("finishUpdate did not dispatch the primed markdown job")
			}
			if len(st.mdInFlight) != 1 {
				t.Fatalf("in-flight jobs = %d, want one: %+v", len(st.mdInFlight), st.mdInFlight)
			}
			for got := range st.mdInFlight {
				if got != want {
					t.Fatalf("Update primed key %+v, View requested %+v", got, want)
				}
			}
		})
	}
}

func TestDashboardMarkdownPrimeSkipsWithoutRenderableViewport(t *testing.T) {
	for _, tc := range []struct {
		name   string
		width  int
		height int
		setup  func(*dashboardView)
	}{
		{name: "zero width", height: 24},
		{name: "zero height", width: 80},
		{name: "document loading", width: 80, height: 24, setup: func(v *dashboardView) {
			v.docLoading = true
		}},
		{name: "document error", width: 80, height: 24, setup: func(v *dashboardView) {
			v.docErr = fmt.Errorf("synthetic document error")
		}},
		{name: "variable picker", width: 80, height: 24, setup: func(v *dashboardView) {
			v.varMode = varPickerSelectVar
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newMarkdownDashboardViewForTest(t, 1)
			v.width, v.height = tc.width, tc.height
			if tc.setup != nil {
				tc.setup(v)
			}
			st := v.tiles[0]
			if cmd := v.finishUpdate(nil); cmd != nil {
				t.Fatal("non-renderable viewport returned a Markdown command")
			}
			if st.mdPending[0] != nil || st.mdPending[1] != nil || len(st.mdInFlight) != 0 {
				t.Fatalf("non-renderable viewport queued Markdown work: pending=%v in-flight=%v",
					st.mdPending, st.mdInFlight)
			}
			if st.mdRequested != ([2]markdownRenderCacheKey{}) {
				t.Fatalf("non-renderable viewport requested Markdown keys: %+v", st.mdRequested)
			}
		})
	}

	t.Run("no tiles", func(t *testing.T) {
		v := newMarkdownDashboardViewForTest(t, 0)
		v.width, v.height = 80, 24
		if cmd := v.finishUpdate(nil); cmd != nil {
			t.Fatal("empty dashboard returned a Markdown command")
		}
		if v.tileRangeCache.valid {
			t.Fatal("empty dashboard primed a tile-range cache")
		}
	})
}

func TestDashboardMarkdownZoomPrimingMatchesViewScroll(t *testing.T) {
	v := newMarkdownDashboardViewForTest(t, 1)
	v.tiles[0].entry.Tile.Content = strings.Repeat("A paragraph with enough words to wrap across the zoomed tile width.\n\n", 40)
	v.zoomed = true
	_ = v.View(80, 24)
	driveCmd(v, v.finishUpdate(nil))
	if !v.tiles[0].mdCaches[1].valid {
		t.Fatal("initial zoom render did not populate its cache")
	}

	v.zoomScroll = 10000
	_ = v.View(80, 24)
	want := v.zoomScroll
	if want == 0 {
		t.Fatal("test content did not require zoom scrolling")
	}
	v.zoomScroll = 10000
	v.finishUpdate(nil)
	if v.zoomScroll != want {
		t.Fatalf("Update priming scroll = %d, View scroll = %d", v.zoomScroll, want)
	}
}

func TestDashboardMarkdownZoomTransitionQueuesRenderThroughApp(t *testing.T) {
	initialSpinner := theme.Spin()
	t.Cleanup(func() {
		for theme.Spin() != initialSpinner {
			theme.Tick()
		}
	})

	v := newMarkdownDashboardViewForTest(t, 1)
	a := &app{ds: v.ds, stack: []viewModel{v}, width: 80, height: 24}
	grid := ansi.Strip(v.View(80, 24))
	if !strings.Contains(grid, "rendering markdown…") {
		t.Fatalf("initial grid did not register a Markdown render:\n%s", grid)
	}

	_, cmd := a.Update(spinnerTickMsg{})
	driveGalleryAppCmd(a, cmd)
	if !v.tiles[0].mdCaches[0].valid || v.Busy() {
		t.Fatalf("grid render did not finish before zoom: cache=%+v busy=%t",
			v.tiles[0].mdCaches[0], v.Busy())
	}

	_, cmd = a.Update(key("enter"))
	driveGalleryAppCmd(a, cmd)
	zoom := ansi.Strip(v.View(80, 24))
	if !v.zoomed || !v.tiles[0].mdCaches[1].valid {
		t.Fatalf("zoom update did not complete its Markdown render: zoomed=%t cache=%+v",
			v.zoomed, v.tiles[0].mdCaches[1])
	}
	if strings.Contains(zoom, "rendering markdown…") ||
		!strings.Contains(zoom, "synthetic-markdown-output-1") {
		t.Fatalf("zoom view lacks completed Glamour output:\n%s", zoom)
	}
}

func TestDashboardMarkdownRenderConcurrencyAcrossResizes(t *testing.T) {
	v := newMarkdownDashboardViewForTest(t, 100)
	var commands []tea.Cmd
	const resizeCount = 20
	finalWidth := 60 + resizeCount - 1
	for resize := range resizeCount {
		cmd := v.Update(bodySizeMsg{width: 60 + resize, height: 30})
		if cmd != nil {
			commands = append(commands, cmd)
		}
		if got := markdownInFlightCount(v); got > maxConcurrentMarkdownRenders {
			t.Fatalf("resize %d started %d in-flight Markdown jobs, limit is %d",
				resize, got, maxConcurrentMarkdownRenders)
		}
		for tileIndex, st := range v.tiles {
			for cacheIndex, pending := range st.mdPending {
				if pending == nil {
					continue
				}
				if pending.key != st.mdRequested[cacheIndex] {
					t.Errorf("tile %d cache %d has stale pending key: %+v, requested %+v",
						tileIndex, cacheIndex, pending.key, st.mdRequested[cacheIndex])
				}
				if _, running := st.mdInFlight[pending.key]; running {
					t.Errorf("tile %d cache %d has the same key pending and in flight", tileIndex, cacheIndex)
				}
			}
		}
	}
	if got := markdownInFlightCount(v); got != maxConcurrentMarkdownRenders {
		t.Fatalf("after resizes, in-flight jobs = %d, want the limit %d",
			got, maxConcurrentMarkdownRenders)
	}
	if len(commands) == 0 {
		t.Fatal("resizes did not return Markdown render commands")
	}

	driveMarkdownRenderCommandsForTest(t, v, commands...)
	if v.Busy() {
		t.Fatal("dashboard remained busy after draining all Markdown work")
	}
	finalMarkdownWidth := max(8, finalWidth-4)
	for tileIndex, st := range v.tiles {
		cache := st.mdCaches[0]
		if !cache.valid || cache.key.width != finalMarkdownWidth || cache.key.zoomed {
			t.Errorf("tile %d cached stale or missing grid output: %+v", tileIndex, cache)
		}
		if marker := fmt.Sprintf("synthetic-markdown-output-%d", tileIndex+1); !strings.Contains(cache.rendered, marker) {
			t.Errorf("tile %d cache lacks its rendered marker %q", tileIndex, marker)
		}
		if len(st.mdInFlight) != 0 || st.mdPending[0] != nil || st.mdPending[1] != nil {
			t.Errorf("tile %d retained Markdown jobs: in-flight=%v pending=%v",
				tileIndex, st.mdInFlight, st.mdPending)
		}
	}
	screen := ansi.Strip(v.View(finalWidth, 30))
	if strings.Contains(screen, "rendering markdown…") {
		t.Fatalf("final-width grid still shows a Markdown placeholder:\n%s", screen)
	}
	for _, tileIndex := range gridOnScreenTileIndicesForTest(v) {
		if cache := v.tiles[tileIndex].mdCaches[0]; !cache.valid || cache.key.width != finalMarkdownWidth {
			t.Errorf("on-screen tile %d does not have final-width output: %+v", tileIndex, cache)
		}
	}
}

func TestDashboardMarkdownRenderDispatchPrioritizesVisibleAndZoomFocus(t *testing.T) {
	v := newMarkdownDashboardViewForTest(t, 20)
	v.View(80, 24)
	v.focus = 10
	v.scrollY = v.tileRanges[10].start
	onScreen := gridOnScreenTileIndicesForTest(v)
	if len(onScreen) == 0 || len(onScreen) == len(v.tiles) {
		t.Fatalf("test viewport has %d on-screen tiles out of %d", len(onScreen), len(v.tiles))
	}
	wantOrder := append([]int(nil), onScreen...)
	visible := make(map[int]bool, len(onScreen))
	for _, index := range onScreen {
		visible[index] = true
	}
	for index := range v.tiles {
		if !visible[index] {
			wantOrder = append(wantOrder, index)
		}
	}
	gotOrder := driveMarkdownRenderCommandsForTest(t, v, v.drainMarkdownJobs())
	if len(gotOrder) != len(wantOrder) {
		t.Fatalf("dispatch completed %d tiles %v, want %d in order %v",
			len(gotOrder), gotOrder, len(wantOrder), wantOrder)
	}
	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Fatalf("dispatch order = %v, want visible-first order %v", gotOrder, wantOrder)
		}
	}

	v.zoomed = true
	for _, focus := range []int{0, len(v.tiles), -1} {
		v.focus = focus
		wantZoomOrder := make([]int, 0, len(v.tiles))
		if focus >= 0 && focus < len(v.tiles) {
			wantZoomOrder = append(wantZoomOrder, focus)
		}
		for index := range v.tiles {
			if index != focus {
				wantZoomOrder = append(wantZoomOrder, index)
			}
		}
		gotZoomOrder := v.markdownDispatchOrder()
		if len(gotZoomOrder) != len(wantZoomOrder) {
			t.Fatalf("zoom dispatch order for focus %d = %v, want %v",
				focus, gotZoomOrder, wantZoomOrder)
		}
		for i := range wantZoomOrder {
			if gotZoomOrder[i] != wantZoomOrder[i] {
				t.Fatalf("zoom dispatch order for focus %d = %v, want %v",
					focus, gotZoomOrder, wantZoomOrder)
			}
		}
	}
	v.focus = len(v.tiles) - 1
	focus := v.focus
	renderMarkdownTile(v.tiles[focus], 76, 200, true)
	renderMarkdownTile(v.tiles[0], 76, 200, true)
	renderMarkdownTile(v.tiles[1], 90, 6, false)
	results := markdownRenderMessagesForTest(t, v.drainMarkdownJobs())
	if len(results) != 1 || results[0].tileIndex != focus || !results[0].key.zoomed {
		t.Fatalf("zoom dispatch = %+v, want only focused tile %d", results, focus)
	}
	if v.tiles[0].mdPending[1] != nil || v.tiles[1].mdPending[0] != nil {
		t.Fatal("drain retained a non-focused zoom job or wrong-mode grid job")
	}
}

func TestDashboardGridOnScreenTileIndicesRespectViewportEdges(t *testing.T) {
	t.Run("missing dimensions", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			width  int
			height int
		}{
			{name: "zero width", height: 24},
			{name: "zero height", width: 80},
		} {
			t.Run(tc.name, func(t *testing.T) {
				v := newMarkdownDashboardViewForTest(t, 2)
				v.width, v.height = tc.width, tc.height
				if got := v.gridOnScreenTileIndices(); len(got) != 0 {
					t.Fatalf("on-screen tiles = %v without a complete viewport, want none", got)
				}
			})
		}

		v := newMarkdownDashboardViewForTest(t, 0)
		v.width, v.height = 80, 24
		if got := v.gridOnScreenTileIndices(); len(got) != 0 || v.tileRangeCache.valid {
			t.Fatalf("empty grid returned tiles %v with cache %+v", got, v.tileRangeCache)
		}
	})

	t.Run("inclusive viewport boundaries", func(t *testing.T) {
		v := newMarkdownDashboardViewForTest(t, 5)
		v.width, v.height = 80, 12
		v.focus = -1
		v.scrollY = 5
		v.tileRanges = []dashboardLineRange{
			{start: 1, end: 4},
			{start: 5, end: 5},
			{start: 7, end: 10},
			{start: 12, end: 12},
			{start: 13, end: 15},
		}
		v.tileRangeCache = dashboardViewportCache{
			width: 80, height: 12, generation: v.tileSetGeneration, headerLines: 4, valid: true,
		}
		got := v.gridOnScreenTileIndices()
		want := []int{1, 2, 3}
		if len(got) != len(want) {
			t.Fatalf("on-screen tiles = %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("on-screen tiles = %v, want %v", got, want)
			}
		}
	})
}

func TestDashboardMarkdownDoesNotQueueDuplicateConcurrentJobs(t *testing.T) {
	st := &tileRenderState{entry: catalog.DashboardTileEntry{
		ID: "synthetic-markdown",
		Tile: catalog.DashboardTile{
			Type: "markdown", Content: "Synthetic markdown.",
		},
	}}
	v := newMarkdownTileTestView(st, false)
	renderMarkdownTile(st, 80, 6, false)
	pending := st.mdPending[0]
	renderMarkdownTile(st, 80, 6, false)
	if st.mdPending[0] != pending {
		t.Fatal("same cache key replaced or duplicated its pending job")
	}
	if pending == nil {
		t.Fatal("markdown cache miss did not queue a pending job")
	}

	v.drainMarkdownJobs()
	renderMarkdownTile(st, 80, 6, false)
	if st.mdPending[0] != nil || len(st.mdInFlight) != 1 {
		t.Fatalf("same key queued while in flight: pending=%v in-flight=%v",
			st.mdPending[0], st.mdInFlight)
	}
}

func newMarkdownDashboardViewForTest(t *testing.T, tileCount int) *dashboardView {
	t.Helper()
	doc := syntheticDashboardDoc(t, tileCount)
	for id, tile := range doc.Tiles {
		tile.Type = "markdown"
		tile.Content = fmt.Sprintf("synthetic-markdown-output-%s", id)
		doc.Tiles[id] = tile
	}
	v := newDashboardView(&dataSource{}, "dashboard-synthetic-markdown-jobs", "Synthetic markdown jobs", nil, catalog.DefaultTimeframe)
	v.doc = doc
	v.documentGeneration = 1
	v.markdownStyle = glamourMarkdownStyle()
	v.buildTiles()
	t.Cleanup(func() {
		if v.generationCancel != nil {
			v.generationCancel()
		}
		if v.viewCancel != nil {
			v.viewCancel()
		}
	})
	return v
}

func markdownInFlightCount(v *dashboardView) int {
	return v.markdownInFlight
}

func driveMarkdownRenderCommandsForTest(t *testing.T, v *dashboardView, commands ...tea.Cmd) []int {
	t.Helper()
	queue := append([]tea.Cmd(nil), commands...)
	var renderedIndices []int
	for steps := 0; len(queue) > 0; steps++ {
		if steps >= 10000 {
			t.Fatal("Markdown render command queue exceeded its test bound")
		}
		cmd := queue[0]
		queue = queue[1:]
		if cmd == nil {
			continue
		}
		msg := cmd()
		if msg == nil {
			continue
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			queue = append(queue, batch...)
			continue
		}
		result, ok := msg.(markdownRenderMsg)
		if !ok {
			t.Fatalf("Markdown render command returned %T, want markdownRenderMsg", msg)
		}
		renderedIndices = append(renderedIndices, result.tileIndex)
		next := v.Update(result)
		if got := markdownInFlightCount(v); got > maxConcurrentMarkdownRenders {
			t.Fatalf("Markdown update started %d in-flight renders, limit is %d",
				got, maxConcurrentMarkdownRenders)
		}
		if next != nil {
			queue = append(queue, next)
		}
	}
	return renderedIndices
}

func markdownRenderMessagesForTest(t *testing.T, cmd tea.Cmd) []markdownRenderMsg {
	t.Helper()
	if cmd == nil {
		return nil
	}
	var results []markdownRenderMsg
	var collect func(tea.Cmd)
	collect = func(current tea.Cmd) {
		if current == nil {
			return
		}
		msg := current()
		if msg == nil {
			return
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, child := range batch {
				collect(child)
			}
			return
		}
		result, ok := msg.(markdownRenderMsg)
		if !ok {
			t.Fatalf("Markdown render command returned %T, want markdownRenderMsg", msg)
		}
		results = append(results, result)
	}
	collect(cmd)
	return results
}

func gridOnScreenTileIndicesForTest(v *dashboardView) []int {
	width, height := max(20, v.width), max(4, v.height)
	v.ensureTileRangeCache(width, height)
	bodyH := max(2, height-v.tileRangeCache.headerLines)
	start := v.scrollY
	end := start + bodyH - 1
	var indices []int
	for index, tileRange := range v.tileRanges {
		if tileRange.start <= end && tileRange.end >= start {
			indices = append(indices, index)
		}
	}
	return indices
}

func completeMarkdownTileForTest(t *testing.T, st *tileRenderState, width, maxLines int, zoomed bool) []string {
	t.Helper()
	v := newMarkdownTileTestView(st, zoomed)

	placeholder := renderMarkdownTile(st, width, maxLines, zoomed)
	if strings.Contains(ansi.Strip(strings.Join(placeholder, "\n")), "rendering markdown…") {
		driveCmd(v, v.drainMarkdownJobs())
	}
	return renderMarkdownTile(st, width, maxLines, zoomed)
}

func newMarkdownTileTestView(st *tileRenderState, zoomed bool) *dashboardView {
	v := newDashboardView(&dataSource{}, "dashboard-synthetic-markdown", "Synthetic markdown", nil, catalog.DefaultTimeframe)
	v.doc = &catalog.DashboardDoc{}
	v.documentGeneration = 1
	v.markdownStyle = glamourMarkdownStyle()
	v.tiles = []*tileRenderState{st}
	v.hasMarkdownTiles = st.entry.Tile.Type == "markdown"
	v.focus = 0
	v.zoomed = zoomed
	st.markdownStyle = v.markdownStyle
	return v
}

func markdownResultForTest(t *testing.T, cmd tea.Cmd) markdownRenderMsg {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a markdown job command")
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		if len(batch) != 1 {
			t.Fatalf("markdown job batch has %d commands, want one", len(batch))
		}
		msg = batch[0]()
	}
	result, ok := msg.(markdownRenderMsg)
	if !ok {
		t.Fatalf("markdown command returned %T, want markdownRenderMsg", msg)
	}
	return result
}
