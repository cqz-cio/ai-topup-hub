package publiccontent

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"strings"
)

//go:embed pro-100.json
var pro100JSON []byte

type Pro100Selection struct {
	LinkTitle, RelatedArticle                                    string
	Path, Title, SEOTitle, SEODescription, Summary, Empty, Guide string
	TitlePattern, ExcludePattern                                 string
}

var pro100 = func() Pro100Selection {
	var page Pro100Selection
	if err := json.Unmarshal(pro100JSON, &page); err != nil {
		panic(err)
	}
	return page
}()

var pro100Tier = regexp.MustCompile(pro100.TitlePattern)
var pro100Excluded = regexp.MustCompile(pro100.ExcludePattern)

func Pro100() Pro100Selection { return pro100 }

// Add one comparison link to the existing related-reading list. A link to
// /products/chatgpt-pro-100-ph is not a link to the selection itself.
func (g RechargeGuide) WithPro100Selection() RechargeGuide {
	g.RelatedLinks = append([]Link{{Title: pro100.LinkTitle, Path: pro100.Path}}, g.RelatedLinks...)
	return g
}

// Match the public tier label, never a regional slug, a price or a supplier ID.
func IsPro100Title(title string) bool {
	title = strings.ToLower(strings.Join(strings.Fields(title), ""))
	return pro100Tier.MatchString(title) && !pro100Excluded.MatchString(title)
}
