package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/nlunga/tempora/internal/api/domain"
	"github.com/nlunga/tempora/internal/api/events"
	"github.com/nlunga/tempora/internal/api/ingest"
	"github.com/nlunga/tempora/internal/contract"
	"github.com/nlunga/tempora/internal/platform/httpx"
)

// internalAPI serves the email engine (see internal/contract). Every route
// sits behind service authentication.
type internalAPI struct {
	logger  *slog.Logger
	domains *domain.Service
	ingest  *ingest.Service
	events  *events.Broker
}

func (in *internalAPI) fail(w http.ResponseWriter, r *http.Request, op string, err error) {
	in.logger.Error(op, "error", err, "request_id", httpx.RequestID(r.Context()))
	httpx.Error(w, r, http.StatusInternalServerError, "internal_error", "Internal error.")
}

// GET /internal/v1/domains/{name}
func (in *internalAPI) domain(w http.ResponseWriter, r *http.Request) {
	name, err := domain.NormalizeName(r.PathValue("name"))
	if err != nil {
		httpx.Error(w, r, http.StatusNotFound, "domain_not_found", "Domain not configured.")
		return
	}
	d, err := in.domains.Store().GetDomainByName(r.Context(), name)
	if errors.Is(err, domain.ErrNotFound) {
		httpx.Error(w, r, http.StatusNotFound, "domain_not_found", "Domain not configured.")
		return
	}
	if err != nil {
		in.fail(w, r, "domain lookup", err)
		return
	}
	resp := contract.DomainResponse{Name: d.Name, AcceptsMail: d.AcceptsMail}
	if d.MaxMessageBytes != nil {
		resp.MaxMessageBytes = *d.MaxMessageBytes
	}
	httpx.JSON(w, http.StatusOK, resp)
}

// GET /internal/v1/recipients/{address}
func (in *internalAPI) recipient(w http.ResponseWriter, r *http.Request) {
	resp, err := in.ingest.Recipient(r.Context(), r.PathValue("address"))
	if errors.Is(err, ingest.ErrMailboxInactive) {
		httpx.Error(w, r, http.StatusNotFound, "recipient_not_found", "Recipient cannot receive mail.")
		return
	}
	if err != nil {
		in.fail(w, r, "recipient lookup", err)
		return
	}
	httpx.JSON(w, http.StatusOK, resp)
}

// maxMetadataBytes bounds the JSON metadata part (bodies included).
const maxMetadataBytes = 24 << 20

// POST /internal/v1/messages — multipart: metadata, then attachments.
func (in *internalAPI) messages(w http.ResponseWriter, r *http.Request) {
	lim := in.ingest.Limits()
	// Attachments arrive decoded (smaller than their base64 form), and the
	// metadata is bounded separately, so this cap is generous but finite.
	r.Body = http.MaxBytesReader(w, r.Body, lim.MaxMessageBytes+maxMetadataBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, contract.CodeInvalidMessage, "Expected multipart/form-data.")
		return
	}
	part, err := mr.NextPart()
	if err != nil || part.FormName() != contract.FieldMetadata {
		httpx.Error(w, r, http.StatusBadRequest, contract.CodeInvalidMessage, "First part must be metadata.")
		return
	}
	var meta contract.IngestMessage
	dec := json.NewDecoder(io.LimitReader(part, maxMetadataBytes))
	if err := dec.Decode(&meta); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, contract.CodeInvalidMessage, "Invalid metadata.")
		return
	}

	delivery, dup, err := in.ingest.Begin(r.Context(), meta)
	if err != nil {
		in.ingestError(w, r, err)
		return
	}
	if dup != nil {
		httpx.JSON(w, http.StatusOK, dup)
		return
	}
	defer delivery.Close()

	for delivery.Expected() > 0 {
		part, err := mr.NextPart()
		if err != nil {
			in.ingestError(w, r, errors.Join(ingest.ErrInvalid, err))
			return
		}
		if part.FormName() != contract.FieldAttachment {
			in.ingestError(w, r, ingest.ErrInvalid)
			return
		}
		if err := delivery.AddAttachment(part); err != nil {
			in.ingestError(w, r, err)
			return
		}
	}
	if _, err := mr.NextPart(); !errors.Is(err, io.EOF) {
		in.ingestError(w, r, ingest.ErrInvalid)
		return
	}
	res, err := delivery.Commit(r.Context())
	if err != nil {
		in.ingestError(w, r, err)
		return
	}
	code := http.StatusCreated
	if res.Duplicate {
		code = http.StatusOK
	} else {
		publish(in.events, events.Event{Kind: events.KindMessage, MailboxID: delivery.MailboxID(), MessageID: res.ID})
	}
	httpx.JSON(w, code, res)
}

func (in *internalAPI) ingestError(w http.ResponseWriter, r *http.Request, err error) {
	var maxErr *http.MaxBytesError
	switch {
	case errors.Is(err, ingest.ErrMailboxInactive):
		httpx.Error(w, r, http.StatusUnprocessableEntity, contract.CodeMailboxInactive, "Recipient cannot receive mail.")
	case errors.Is(err, ingest.ErrTooLarge), errors.As(err, &maxErr):
		httpx.Error(w, r, http.StatusRequestEntityTooLarge, contract.CodeTooLarge, "Message or attachment too large.")
	case errors.Is(err, ingest.ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, contract.CodeInvalidMessage, "Invalid message upload.")
	default:
		in.fail(w, r, "ingest message", err)
	}
}
