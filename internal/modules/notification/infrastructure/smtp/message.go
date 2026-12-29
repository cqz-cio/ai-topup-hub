package smtp

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/textproto"
)

type messageContent struct {
	plain          string
	html           string
	attachmentName string
	attachmentText string
}

func addTextPart(writer *multipart.Writer, mediaType, text string) error {
	part, err := writer.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {mediaType + "; charset=UTF-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	if err != nil {
		return err
	}
	qp := quotedprintable.NewWriter(part)
	if _, err := qp.Write([]byte(text)); err != nil {
		return err
	}
	return qp.Close()
}

func composeMessage(from, to, subject, replyTo string, content messageContent) ([]byte, error) {
	if content.html == "" && content.attachmentName == "" {
		return []byte(buildEmailMessage(from, to, subject, content.plain, replyTo)), nil
	}
	var message, alternatives bytes.Buffer
	writeStandardHeaders(&message, from, to, subject, replyTo)
	var alternativeType string
	if content.html != "" {
		parts := multipart.NewWriter(&alternatives)
		alternativeType = fmt.Sprintf("multipart/alternative; boundary=%q", parts.Boundary())
		if err := addTextPart(parts, "text/plain", content.plain); err != nil {
			return nil, err
		}
		if err := addTextPart(parts, "text/html", content.html); err != nil {
			return nil, err
		}
		if err := parts.Close(); err != nil {
			return nil, err
		}
	}
	if content.attachmentName == "" {
		fmt.Fprintf(&message, "Content-Type: %s\r\n\r\n", alternativeType)
		message.Write(alternatives.Bytes())
		return message.Bytes(), nil
	}
	mixed := multipart.NewWriter(&message)
	fmt.Fprintf(&message, "Content-Type: multipart/mixed; boundary=%q\r\n\r\n", mixed.Boundary())
	if content.html == "" {
		if err := addTextPart(mixed, "text/plain", content.plain); err != nil {
			return nil, err
		}
	} else {
		part, err := mixed.CreatePart(textproto.MIMEHeader{"Content-Type": {alternativeType}})
		if err != nil {
			return nil, err
		}
		if _, err := part.Write(alternatives.Bytes()); err != nil {
			return nil, err
		}
	}
	file, err := mixed.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {"text/plain; charset=UTF-8"},
		"Content-Disposition":       {mime.FormatMediaType("attachment", map[string]string{"filename": content.attachmentName})},
		"Content-Transfer-Encoding": {"base64"},
	})
	if err != nil {
		return nil, err
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(content.attachmentText))
	for len(encoded) > 0 {
		n := min(len(encoded), 76)
		if _, err := fmt.Fprintf(file, "%s\r\n", encoded[:n]); err != nil {
			return nil, err
		}
		encoded = encoded[n:]
	}
	if err := mixed.Close(); err != nil {
		return nil, err
	}
	return message.Bytes(), nil
}
