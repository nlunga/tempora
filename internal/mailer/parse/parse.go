// Package parse turns a raw RFC 5322 message into the ingest form the core
// backend stores.
//
// Design rules:
//   - Bounded memory: bodies are read up to fixed caps, attachments are
//     streamed to temporary files, and part count and nesting depth are
//     limited.
//   - Never fail permanently on content. A malformed message is stored as
//     well as it can be (falling back to the raw text) rather than being
//     dropped after Postfix accepted it. Only I/O errors are returned.
//   - All text is decoded to valid UTF-8; unknown charsets fall back to the
//     raw bytes with invalid sequences replaced.
package parse

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/charset"
	"github.com/emersion/go-message/mail"

	"github.com/nlunga/tempora/internal/contract"
)

// Limits bound parsing work.
type Limits struct {
	MaxAttachmentBytes int64
	MaxAttachments     int
	MaxParts           int
	MaxDepth           int
	MaxHeaderBytes     int64
	MaxTextBytes       int
	MaxHTMLBytes       int
}

// DefaultLimits returns conservative limits for the given attachment caps.
func DefaultLimits(maxAttachmentBytes int64, maxAttachments int) Limits {
	return Limits{
		MaxAttachmentBytes: maxAttachmentBytes, MaxAttachments: maxAttachments,
		MaxParts: 200, MaxDepth: 12, MaxHeaderBytes: 256 << 10,
		MaxTextBytes: contract.MaxTextBodyBytes, MaxHTMLBytes: contract.MaxHTMLBodyBytes,
	}
}

// Result is a parsed message. Files[i] holds the content of
// Message.Attachments[i]; the caller removes them with Cleanup.
type Result struct {
	Message contract.IngestMessage
	Files   []string
	// Malformed is set when the structure could not be fully parsed.
	Malformed bool
}

// Cleanup removes the attachment temporary files.
func (r *Result) Cleanup() {
	for _, f := range r.Files {
		_ = os.Remove(f)
	}
}

// TruncationNotice is appended to bodies cut at the size cap.
const TruncationNotice = "\n\n[Tempora: the rest of this message was too long to display.]"

type parser struct {
	lim     Limits
	workDir string
	res     *Result
	parts   int
	text    strings.Builder
	html    strings.Builder
	textCut bool
	htmlCut bool
}

func init() {
	// Decode the common legacy charsets (ISO-8859-*, Windows-125x, ...).
	message.CharsetReader = charset.Reader
}

// Parse parses the message in src (size bytes). Attachment files are
// created in workDir.
func Parse(src io.ReadSeeker, size int64, workDir string, lim Limits) (*Result, error) {
	res := &Result{Message: contract.IngestMessage{SizeBytes: size, Attachments: []contract.IngestAttachment{}}}
	p := &parser{lim: lim, workDir: workDir, res: res}

	ent, err := message.ReadWithOptions(bufio.NewReaderSize(src, 32<<10), &message.ReadOptions{MaxHeaderBytes: lim.MaxHeaderBytes})
	if err != nil && ent == nil {
		// The header block itself is unreadable: keep the raw text.
		res.Malformed = true
		if err := p.fallback(src); err != nil {
			return nil, err
		}
		p.finish()
		return res, nil
	}
	if err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err) {
		res.Malformed = true
	}
	p.headers(mail.Header{Header: ent.Header})
	if err := p.walk(ent, 0); err != nil {
		if isIOError(err) {
			res.Cleanup()
			return nil, err
		}
		res.Malformed = true
	}
	p.finish()
	return res, nil
}

// ioError marks failures of the local filesystem, as opposed to content
// errors from a malformed message.
type ioError struct{ err error }

func (e ioError) Error() string { return e.err.Error() }
func (e ioError) Unwrap() error { return e.err }

func isIOError(err error) bool {
	var e ioError
	return errors.As(err, &e)
}

func (p *parser) fallback(src io.ReadSeeker) error {
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return ioError{err}
	}
	p.appendBody(&p.text, &p.textCut, p.lim.MaxTextBytes, src)
	p.res.Message.Subject = "(unreadable message)"
	return nil
}

func (p *parser) headers(h mail.Header) {
	m := &p.res.Message
	if s, err := h.Subject(); err == nil {
		m.Subject = s
	} else {
		m.Subject = h.Get("Subject")
	}
	if from, err := h.AddressList("From"); err == nil && len(from) > 0 {
		m.FromAddress, m.FromName = from[0].Address, from[0].Name
	} else if raw, err := h.Text("From"); err == nil {
		m.FromAddress = raw
	} else {
		m.FromAddress = h.Get("From")
	}
	if to, err := h.Text("To"); err == nil {
		m.ToAddress = to
	} else {
		m.ToAddress = h.Get("To")
	}
	if id, err := h.MessageID(); err == nil {
		m.MessageID = id
	}
	if d, err := h.Date(); err == nil && !d.IsZero() && d.Year() > 1970 && d.Year() < 3000 {
		utc := d.UTC()
		m.SentAt = &utc
	}
}

func (p *parser) walk(e *message.Entity, depth int) error {
	p.parts++
	if p.parts > p.lim.MaxParts || depth > p.lim.MaxDepth {
		p.res.Malformed = true
		return nil
	}
	if ctype, params, _ := e.Header.ContentType(); strings.HasPrefix(ctype, "multipart/") && params["boundary"] == "" {
		// A multipart type without a boundary cannot be split; keep the
		// content as text rather than losing it.
		p.res.Malformed = true
		p.appendBody(&p.text, &p.textCut, p.lim.MaxTextBytes, e.Body)
		return nil
	}
	if mr := e.MultipartReader(); mr != nil {
		for {
			part, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil && part == nil {
				return err // broken boundary: keep what was parsed
			}
			if err := p.walk(part, depth+1); err != nil {
				return err
			}
		}
	}
	return p.leaf(e)
}

func (p *parser) leaf(e *message.Entity) error {
	ctype, cparams, err := e.Header.ContentType()
	if err != nil || ctype == "" {
		ctype = "text/plain"
	}
	disp, dparams, _ := e.Header.ContentDisposition()
	filename := decodeWord(dparams["filename"])
	if filename == "" {
		filename = decodeWord(cparams["name"])
	}

	isBodyType := ctype == "text/plain" || ctype == "text/html"
	if isBodyType && disp != "attachment" && filename == "" {
		if ctype == "text/html" {
			p.appendBody(&p.html, &p.htmlCut, p.lim.MaxHTMLBytes, e.Body)
		} else {
			p.appendBody(&p.text, &p.textCut, p.lim.MaxTextBytes, e.Body)
		}
		return nil
	}
	if ctype == "message/rfc822" && filename == "" {
		filename = "attached-message.eml"
	}
	return p.attachment(e, ctype, disp, filename)
}

func (p *parser) appendBody(b *strings.Builder, cut *bool, limit int, r io.Reader) {
	if *cut {
		_, _ = io.Copy(io.Discard, r)
		return
	}
	if b.Len() > 0 {
		b.WriteString("\n\n")
	}
	room := limit - b.Len()
	if room <= 0 {
		*cut = true
		return
	}
	data, _ := io.ReadAll(io.LimitReader(r, int64(room)+1)) // decoding errors keep what was read
	if len(data) > room {
		data, *cut = data[:room], true
		_, _ = io.Copy(io.Discard, r)
	}
	b.WriteString(strings.ToValidUTF8(string(data), "�"))
}

func (p *parser) attachment(e *message.Entity, ctype, disp, filename string) error {
	m := &p.res.Message
	if len(m.Attachments) >= p.lim.MaxAttachments {
		m.OmittedAttachments++
		return nil
	}
	f, err := os.CreateTemp(p.workDir, "att-*")
	if err != nil {
		return ioError{err}
	}
	name := f.Name()
	n, copyErr := io.Copy(f, io.LimitReader(e.Body, p.lim.MaxAttachmentBytes+1))
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return ioError{err}
	}
	if n > p.lim.MaxAttachmentBytes {
		_ = os.Remove(name)
		m.OmittedAttachments++
		return nil
	}
	if copyErr != nil {
		// Corrupt encoding: keep the decoded prefix and mark the message.
		p.res.Malformed = true
	}
	contentID := strings.Trim(e.Header.Get("Content-Id"), "<> \t")
	m.Attachments = append(m.Attachments, contract.IngestAttachment{
		Filename:    filename,
		ContentType: ctype,
		SizeBytes:   n,
		ContentID:   contentID,
		Inline:      disp == "inline" || (disp == "" && contentID != ""),
	})
	p.res.Files = append(p.res.Files, name)
	return nil
}

func (p *parser) finish() {
	m := &p.res.Message
	if p.text.Len() > 0 || p.textCut {
		s := p.text.String()
		if p.textCut {
			s += TruncationNotice
		}
		m.TextBody = &s
	}
	if p.html.Len() > 0 {
		s := p.html.String()
		m.HTMLBody = &s
	}
	if p.htmlCut {
		// Truncated HTML may be broken markup; offer the text instead and
		// say so.
		if m.TextBody == nil {
			s := TruncationNotice
			m.TextBody = &s
		}
	}
}

var wordDecoder = &mime.WordDecoder{CharsetReader: charset.Reader}

// decodeWord decodes RFC 2047 encoded-words, as some mailers use them in
// filename parameters despite RFC 2231.
func decodeWord(s string) string {
	if !strings.Contains(s, "=?") {
		return s
	}
	if d, err := wordDecoder.DecodeHeader(s); err == nil {
		return d
	}
	return s
}

// NewWorkDir creates a private temporary directory for one parse.
func NewWorkDir(base string) (string, error) {
	if err := os.MkdirAll(base, 0o750); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(base, fmt.Sprintf("job-%d-", time.Now().UnixNano()))
	if err != nil {
		return "", err
	}
	return filepath.Clean(dir), nil
}
