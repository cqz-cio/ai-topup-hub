package publicpage

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestArticleFAQFormats(t *testing.T) {
	body := `<h2>正文</h2><p><strong>普通标题？</strong>不要提取</p>
	<h2>06 常见问题</h2>
	<p><strong>到期了？</strong>先看<a href="/blog">说明</a>。</p>
	<ul><li><strong>余额不够？</strong>查看余额。</li><li><strong>第三点：</strong>不是问题。</li></ul>
	<p><strong>本站客服微信：<a>客服</a>。</strong>联系入口。</p>
	<h3>保留记录?</h3><p>核对<b>账号</b>。</p><p>编辑署名</p>
	<h3>空答案？</h3><p> </p><h3>缺答案？</h3>
	<h3>余额不够？</h3><p>重复。</p>
	<h2>相关阅读</h2><h3>其他问题？</h3><p>不属于 FAQ。</p>`
	want := []questionAnswer{{"到期了？", "先看 说明 。"}, {"余额不够？", "查看余额。"}, {"保留记录?", "核对账号。"}}
	if got := visibleFAQs(body, true); !reflect.DeepEqual(got, want) {
		t.Fatalf("article questions: %#v", got)
	}
	if got := visibleFAQs("<h2>FAQ</h2><li><strong>Q?</strong>A</li><p><strong>标题</strong>说明</p>", false); !reflect.DeepEqual(got, []questionAnswer{{"标题", "说明"}}) {
		t.Fatalf("product behavior changed: %#v", got)
	}
}

func TestArticleFAQGraph(t *testing.T) {
	for _, kind := range []string{"article", "notice"} {
		page := Page{Kind: kind, Path: "/blog/a", Title: "标题"}
		for _, test := range []struct {
			body  string
			count int
		}{
			{"<h2>FAQ</h2><ul><li><strong>问题？</strong>答案。</li></ul>", 1},
			{"<h2>FAQ</h2><h3>问题？</h3><p>答案。</p>", 1},
			{"<h2>常见问题</h2><p><strong>问题？</strong>答案。</p>", 1},
			{"<h2>常见问题</h2><p><strong>客服：</strong>联系方式。</p>", 0},
			{"<h2>正文</h2><p><strong>问题？</strong>答案。</p>", 0},
		} {
			var graph struct {
				Items []struct {
					Type string `json:"@type"`
					ID   string `json:"@id"`
					QAs  []any  `json:"mainEntity"`
				} `json:"@graph"`
			}
			if err := json.Unmarshal([]byte(documentSemantics(page, test.body, "https://example.org")), &graph); err != nil {
				t.Fatal(err)
			}
			if len(graph.Items) != 1+test.count || graph.Items[0].Type != "BreadcrumbList" {
				t.Fatalf("unexpected graph: %#v", graph)
			}
			if test.count == 1 {
				item := graph.Items[1]
				if item.Type != "FAQPage" || item.ID != "https://example.org/blog/a#faq" || len(item.QAs) != 1 {
					t.Fatalf("unexpected FAQ: %#v", item)
				}
			}
		}
	}
}
