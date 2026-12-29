package smtp

import (
	"bytes"
	_ "embed"
	"html/template"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/dujiao-next/internal/modules/notification/contract"
)

//go:embed storefront.html
var storefrontHTML string

var storefrontTemplate = template.Must(template.New("storefront-mail").Parse(storefrontHTML))

// Keep links clickable and the displayed currency next to its amount on narrow screens.
var mailInlineValue = regexp.MustCompile("(?i:https?://)[^[:space:]<>\"，。；、（）【】]+|[-+]?[0-9][0-9.,]*[ \t]+(?:CNY|USD|USDT|RMB)\\b")

type mailFragment struct {
	Text   string
	Link   bool
	Amount bool
}

type mailLine struct {
	Label string
	Parts []mailFragment
}

func lineForHTML(line string) mailLine {
	var out mailLine
	if label, value, found := strings.Cut(line, "："); found && utf8.RuneCountInString(label) <= 16 {
		out.Label, line = label+"：", value
	}
	start := 0
	for _, match := range mailInlineValue.FindAllStringIndex(line, -1) {
		raw := line[match[0]:match[1]]
		isLink := strings.HasPrefix(strings.ToLower(raw), "http")
		if isLink {
			raw = strings.TrimRight(raw, ".,;!?")
		}
		out.Parts = append(out.Parts, mailFragment{Text: line[start:match[0]]}, mailFragment{Text: raw, Link: isLink, Amount: !isLink})
		start = match[0] + len(raw)
	}
	out.Parts = append(out.Parts, mailFragment{Text: line[start:]})
	return out
}

type storefrontLetter struct {
	Title      string
	Snippet    string
	Paragraphs [][]mailLine
	Recovery   *contract.BalanceRecoveryEmailInput
}

func renderStorefrontEmail(subject, plain string, recovery *contract.BalanceRecoveryEmailInput) (string, error) {
	title := strings.TrimSpace(strings.Replace(subject, "【"+contract.BalanceRecoveryBrand+"】", "", 1))
	first, _, _ := strings.Cut(plain, "\n")
	if number, ok := strings.CutPrefix(strings.TrimSpace(first), "订单号："); ok && strings.TrimSpace(number) != "" {
		title = strings.TrimSuffix(title, " · "+strings.TrimSpace(number))
	}
	if title == "" {
		title = subject
	}
	letter := storefrontLetter{Title: title, Recovery: recovery}
	lines := strings.Split(strings.ReplaceAll(plain, "\r\n", "\n"), "\n")
	var paragraph []mailLine
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			if letter.Snippet == "" {
				snippet := []rune(strings.TrimSpace(line))
				letter.Snippet = string(snippet[:min(len(snippet), 90)])
			}
			paragraph = append(paragraph, lineForHTML(line))
		} else if len(paragraph) > 0 {
			letter.Paragraphs = append(letter.Paragraphs, paragraph)
			paragraph = nil
		}
	}
	if len(paragraph) > 0 {
		letter.Paragraphs = append(letter.Paragraphs, paragraph)
	}
	if recovery != nil {
		letter.Snippet = letter.Title
	}
	var out bytes.Buffer
	err := storefrontTemplate.Execute(&out, letter)
	return out.String(), err
}
