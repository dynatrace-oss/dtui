package tui

import (
	"errors"
	"unicode"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

const (
	maxMarkdownTokenRunes = 256
	maxMarkdownNesting    = 8
	maxMarkdownCost       = 32 * 1024
)

var errMarkdownTooComplex = errors.New("markdown too complex to render")

func renderGlamourMarkdown(source string, width int, style string) (string, error) {
	if markdownTooComplex(source) {
		return "", errMarkdownTooComplex
	}
	renderer, err := glamour.NewTermRenderer(
		glamour.WithStandardStyle(style),
		glamour.WithWordWrap(width),
	)
	if err != nil {
		return "", err
	}
	return renderer.Render(source)
}

func markdownTooComplex(text string) bool {
	tokenRunes := 0
	for _, r := range text {
		if unicode.IsSpace(r) {
			tokenRunes = 0
			continue
		}
		tokenRunes++
		if tokenRunes > maxMarkdownTokenRunes {
			return true
		}
	}
	metrics := markdownASTMetrics(text)
	return metrics.maxDepth > maxMarkdownNesting || metrics.cost > maxMarkdownCost
}

type markdownCostMetrics struct {
	maxDepth int
	cost     int
}

func markdownASTMetrics(source string) markdownCostMetrics {
	document := goldmark.New(
		goldmark.WithExtensions(extension.GFM, extension.DefinitionList),
		goldmark.WithParserOptions(parser.WithAutoHeadingID()),
	).Parser().Parse(text.NewReader([]byte(source)))
	var metrics markdownCostMetrics
	depth := 0
	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		_, blockquote := node.(*ast.Blockquote)
		_, listItem := node.(*ast.ListItem)
		container := blockquote || listItem
		if !entering {
			if container {
				depth--
			}
			return ast.WalkContinue, nil
		}

		if depth > metrics.maxDepth {
			metrics.maxDepth = depth
		}
		if depth > maxMarkdownNesting {
			metrics.maxDepth = depth
			return ast.WalkStop, nil
		}
		if node.Type() == ast.TypeBlock && node.Lines().Len() > 0 {
			segmentBytes := 0
			for i := range node.Lines().Len() {
				segment := node.Lines().At(i)
				segmentBytes += segment.Len()
			}
			if addMarkdownCost(&metrics, segmentBytes, depth) {
				return ast.WalkStop, nil
			}
		}
		if container {
			if depth+1 > maxMarkdownNesting {
				metrics.maxDepth = depth + 1
				return ast.WalkStop, nil
			}
			if addMarkdownCost(&metrics, 16, depth) {
				return ast.WalkStop, nil
			}
			depth++
			if depth > metrics.maxDepth {
				metrics.maxDepth = depth
			}
		}
		return ast.WalkContinue, nil
	})
	return metrics
}

func addMarkdownCost(metrics *markdownCostMetrics, units, depth int) bool {
	if units == 0 {
		return false
	}
	remaining := maxMarkdownCost - metrics.cost
	weight := depth + 1
	if weight > remaining/weight {
		metrics.cost = maxMarkdownCost + 1
		return true
	}
	weightSquared := weight * weight
	if units > remaining/weightSquared {
		metrics.cost = maxMarkdownCost + 1
		return true
	}
	metrics.cost += units * weightSquared
	return metrics.cost > maxMarkdownCost
}

func glamourMarkdownStyle() string {
	if lipgloss.HasDarkBackground() {
		return "dark"
	}
	return "light"
}
