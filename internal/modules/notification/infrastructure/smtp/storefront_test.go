package smtp

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
)

func TestStorefrontAlternativeKeepsPlainTextLinksAndAttachment(t *testing.T) {
	const subject = "【π星卡社】成交与上游余额"
	const plain = "成交金额：125.00 CNY\n商品：A & B <测试>\n\n采购金额：15.92 USD\n剩余余额：67.00 USD\n查看：https://www.qzweb.cloud/?a=1&b=2。"
	html, err := renderStorefrontEmail(subject, plain, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"patrick-icon.png", ">π星卡社<", "125.00 CNY", "15.92 USD", "67.00 USD", "&lt;测试&gt;", "href=\"https://www.qzweb.cloud/?a=1&amp;b=2\""} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
	}
	attachment := strings.Repeat("sample-valid-bytes\r\n", 14)
	raw, err := composeMessage("mailer@example.invalid", "owner@example.invalid", subject, "", messageContent{
		plain: plain, html: html, attachmentName: "交付结果.txt", attachmentText: attachment,
	})
	if err != nil {
		t.Fatal(err)
	}
	message, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	mixed := readMultipart(t, message.Header.Get("Content-Type"), message.Body, "multipart/mixed")
	first, err := mixed.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	alternative := readMultipart(t, first.Header.Get("Content-Type"), first, "multipart/alternative")
	for _, want := range []struct{ mediaType, body string }{{"text/plain", plain}, {"text/html", html}} {
		part, err := alternative.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		read, err := io.ReadAll(part)
		if err != nil || !strings.HasPrefix(part.Header.Get("Content-Type"), want.mediaType) || strings.ReplaceAll(string(read), "\r\n", "\n") != want.body {
			t.Fatalf("incorrect %s alternative", want.mediaType)
		}
	}
	if _, err := alternative.NextPart(); err != io.EOF {
		t.Fatalf("unexpected alternative: %v", err)
	}
	file, err := mixed.NextPart()
	if err != nil || file.FileName() != "交付结果.txt" {
		t.Fatalf("attachment name: %v", err)
	}
	decoded, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, file))
	if err != nil || string(decoded) != attachment {
		t.Fatalf("attachment content: %v", err)
	}
	if _, err := mixed.NextPart(); err != io.EOF {
		t.Fatalf("unexpected attachment: %v", err)
	}
}

func readMultipart(t *testing.T, header string, body io.Reader, want string) *multipart.Reader {
	t.Helper()
	kind, params, err := mime.ParseMediaType(header)
	if err != nil || kind != want {
		t.Fatalf("expected %s, got %s (%v)", want, kind, err)
	}
	return multipart.NewReader(body, params["boundary"])
}
