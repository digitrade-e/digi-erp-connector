package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/digitrade-e/digi-erp-connector/internal/api/dto"
	"github.com/digitrade-e/digi-erp-connector/internal/api/respond"
	"github.com/digitrade-e/digi-erp-connector/internal/config"
	"github.com/digitrade-e/digi-erp-connector/internal/erp/hasavshevet"
)

// NewSendOrderHandler returns a handler that validates an order request,
// enqueues it on the Hasavshevet single-worker queue, and returns 202 Accepted
// with a job ID that can be used to track processing status.
//
// Using async processing means the HTTP response is returned immediately;
// the caller does not block while IMOVEIN files are written and has.exe runs.
//
// historyId is the order's idempotency key (DIG-1291) when the queue has the
// key index: a repeat answers 202 with the first jobId, the order's current
// status and "replay": true, and writes nothing — except an order that failed
// before any file was written, which it queues again under the same number
// (status queued). An index entry that cannot be read answers 500
// ORDER_INDEX_UNREADABLE — never 202, never a new number.
//
// ordersConfigured tells the handler whether this installation can process
// orders at all — it needs erp: hasavshevet and a sendOrderDir. A node deployed
// only to serve queries has neither, and must refuse orders up front: accepting
// them with 202 and failing inside the worker looks like success to the caller
// and only surfaces on a status poll nobody makes.
func NewSendOrderHandler(queue *hasavshevet.OrderQueue, ordersConfigured bool) http.HandlerFunc {
	return newSendOrderHandler(queue, ordersConfigured, nil)
}

// NewSendOrderV2Handler is POST /api/v2/sendOrder (plan 087, DIG-1563):
// today's sendOrder plus an optional documentRule — which counter numbers the
// order and which typed folder it goes to, by key — resolved against the
// box's documents block before anything is reserved (a repeat of a known
// historyId is answered against its frozen rule instead: review m3). No rule = exactly
// /api/sendOrder's answer and output. A connector older than v1.0.30 answers
// this route 404 (nothing written), so a caller never has its rule dropped.
//
// Refusals: a malformed rule (an unknown, duplicate or wrong-case key, a
// value of the wrong type, v other than 1), an unknown folder or counter, one
// of the wrong kind, a test counter into a production folder or a production
// counter into a test folder (review m10), temporary
// without a prefix, a retired counter: 400 VALIDATION_ERROR with
// details.field documentRule/<key>, nothing written. A repeat of a historyId
// with another rule than its first: 409 DOCUMENT_RULE_CONFLICT. The counter's
// next number outside its range: 503 COUNTER_EXHAUSTED. The 202 echoes
// {counter, number, fileName, folder}.
func NewSendOrderV2Handler(queue *hasavshevet.OrderQueue, cfg config.Config) http.HandlerFunc {
	return newSendOrderHandler(queue, cfg.OrdersConfigured(), &cfg)
}

// newSendOrderHandler is both routes: v2 (rules from cfg) when cfg is set.
func newSendOrderHandler(queue *hasavshevet.OrderQueue, ordersConfigured bool, v2 *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		if !ordersConfigured {
			respond.Error(w, http.StatusNotImplemented,
				"This connector is not configured to send orders (requires erp: hasavshevet and sendOrderDir)",
				"ORDERS_NOT_CONFIGURED", nil)
			return
		}

		var req dto.SendOrderRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			badJSONRequest(w)
			return
		}

		// Validate required top-level fields
		var missing []string
		if req.DocumentType == "" {
			missing = append(missing, "documentType")
		}
		if req.UserExtID == "" {
			missing = append(missing, "userExtId")
		}
		if req.DueDate == "" {
			missing = append(missing, "dueDate")
		}
		if req.CreatedDate == "" {
			missing = append(missing, "createdDate")
		}
		if req.Discount == nil {
			missing = append(missing, "discount")
		}
		if req.HistoryID == "" {
			missing = append(missing, "historyId")
		}
		if req.Total == nil {
			missing = append(missing, "total")
		}
		if len(req.Details) == 0 {
			missing = append(missing, "details (must be non-empty array)")
		}
		if len(missing) > 0 {
			respond.Error(w, http.StatusBadRequest,
				"Missing required fields: "+joinStrings(missing), "VALIDATION_ERROR", nil)
			return
		}

		// Validate document type
		switch req.DocumentType {
		case "ORDER", "QUOATE", "RETURN":
		default:
			respond.Error(w, http.StatusBadRequest,
				"Invalid documentType; allowed: ORDER, QUOATE, RETURN", "VALIDATION_ERROR", nil)
			return
		}

		// Validate each detail line
		for i, item := range req.Details {
			var itemMissing []string
			if item.Title == "" {
				itemMissing = append(itemMissing, "title")
			}
			if item.SKU == "" {
				itemMissing = append(itemMissing, "sku")
			}
			if item.Quantity == nil {
				itemMissing = append(itemMissing, "quantity")
			} else if *item.Quantity == 0 {
				respond.Error(w, http.StatusBadRequest,
					"details["+itoa(i)+"]: quantity cannot be zero (Hasavshevet spec line23)",
					"VALIDATION_ERROR", nil)
				return
			}
			if item.OriginalPrice == nil {
				itemMissing = append(itemMissing, "originalPrice")
			}
			if item.SinglePrice == nil {
				itemMissing = append(itemMissing, "singlePrice")
			}
			if item.TotalPrice == nil {
				itemMissing = append(itemMissing, "totalPrice")
			}
			if item.Discount == nil {
				itemMissing = append(itemMissing, "discount")
			}
			if len(itemMissing) > 0 {
				respond.Error(w, http.StatusBadRequest,
					"Missing fields in details["+itoa(i)+"]: "+joinStrings(itemMissing),
					"VALIDATION_ERROR", nil)
				return
			}
		}

		// Map DTO → internal request
		details := make([]hasavshevet.OrderLineItem, 0, len(req.Details))
		for i, d := range req.Details {
			// The line's warehouse (DIG-1741): parsed like the order-level
			// one (wholeNumber), before anything is reserved.
			var lineWarehouse int
			if fe := parseWholeNumber("details["+itoa(i)+"]/warehouse", d.Warehouse, &lineWarehouse); fe != nil {
				respond.Error(w, http.StatusBadRequest, fe.Error(), "VALIDATION_ERROR", map[string]any{"field": fe.Field})
				return
			}
			var packs float64
			if d.Packs != nil {
				packs = *d.Packs
			}
			details = append(details, hasavshevet.OrderLineItem{
				Title:         d.Title,
				SKU:           d.SKU,
				Quantity:      *d.Quantity,
				Packs:         packs,
				OriginalPrice: *d.OriginalPrice,
				SinglePrice:   *d.SinglePrice,
				TotalPrice:    *d.TotalPrice,
				Discount:      *d.Discount,
				Note:          d.Note,
				Warehouse:     lineWarehouse,
			})
		}

		// Line notes (DIG-1551): checked before anything is reserved, so one
		// that does not fit field 71 is a 400 and never a number given away.
		err := hasavshevet.ValidateLineNotes(details)
		if err == nil {
			err = hasavshevet.ValidateLineWarehouses(details)
		}
		if err != nil {
			var fe *hasavshevet.FieldError
			if errors.As(err, &fe) {
				respond.Error(w, http.StatusBadRequest, fe.Error(), "VALIDATION_ERROR", map[string]any{"field": fe.Field})
				return
			}
			respond.Error(w, http.StatusBadRequest, err.Error(), "VALIDATION_ERROR", nil)
			return
		}

		orderReq := hasavshevet.OrderRequest{
			DocumentType:  req.DocumentType,
			UserExtID:     req.UserExtID,
			DueDate:       req.DueDate,
			CreatedDate:   req.CreatedDate,
			Comment:       req.Comment,
			Discount:      *req.Discount,
			HistoryID:     req.HistoryID,
			Total:         *req.Total,
			Currency:      req.Currency,
			CustomerEmail: req.CustomerEmail,
			Details:       details,
		}

		// Document fields (DIG-1295): checked here, before anything is
		// reserved, so a bad one is a 400 and never a number given away.
		if fe := applyDocumentFields(&orderReq, req); fe != nil {
			respond.Error(w, http.StatusBadRequest, fe.Error(), "VALIDATION_ERROR", map[string]any{"field": fe.Field})
			return
		}

		// Header fields (DIG-1315): the same, and echoed in the answer.
		headerApplied, fe := applyOrderHeader(&orderReq, req.Header)
		if fe != nil {
			respond.Error(w, http.StatusBadRequest, fe.Error(), "VALIDATION_ERROR", map[string]any{"field": fe.Field})
			return
		}

		// The documentRule (plan 087, v2 only): parsed strictly here. Its keys
		// — and the layout this connector writes (sendOrderFormat legacy,
		// DIG-1297, or the rule's folder's layout), which may be narrower than
		// a number: refused, never cut — are checked against the box by
		// Accept, and only for a new order (review m3): a repeat of a known
		// historyId is answered against the rule frozen at its reservation,
		// even when the folder or counter key is gone.
		if v2 != nil {
			rule, fe := parseDocumentRule(req.DocumentRule)
			if fe != nil {
				respond.Error(w, http.StatusBadRequest, fe.Error(), "VALIDATION_ERROR", map[string]any{"field": fe.Field})
				return
			}
			orderReq.Rule = rule
		}

		// Customer details supplied with the order skip the [dbo].[Accounts]
		// lookup, which is what lets a connector with no database build orders.
		if a := req.Account; a != nil {
			orderReq.Account = &hasavshevet.AccountDetails{
				AccountKey: a.AccountKey,
				FullName:   a.FullName,
				Address:    a.Address,
				City:       a.City,
				Phone:      a.Phone,
				Agent:      a.Agent,
				HProtect:   a.HProtect,
			}
		}

		acc, err := queue.Accept(orderReq)
		if err != nil {
			writeSendOrderError(w, err)
			return
		}

		answer := dto.SendOrderAccepted{
			Status: string(acc.Status),
			JobID:  acc.JobID,
			Replay: acc.Replay,
			Meta:   dto.SendOrderMeta{DurationMs: time.Since(start).Milliseconds()},
		}
		if headerApplied != nil {
			answer.HeaderApplied = &headerApplied
		}
		if a := acc.Rule; a != nil {
			answer.Counter, answer.Number, answer.FileName, answer.Folder = a.Counter, a.Number, a.FileName, a.Folder
		}
		respond.JSON(w, http.StatusAccepted, answer)
	}
}

// parseDocumentRule reads the documentRule object (plan 087): nil for absent
// or null; otherwise every key known, given once and in its case, v the
// number 1, folder and counter non-empty strings, temporary a boolean or its
// text (parseFlag; absent or null = false). A *FieldError names "documentRule" or
// "documentRule/<key>"; a value is never echoed.
func parseDocumentRule(raw json.RawMessage) (*hasavshevet.DocumentRule, *hasavshevet.FieldError) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if raw[0] != '{' {
		return nil, &hasavshevet.FieldError{Field: "documentRule", Reason: "must be a JSON object"}
	}
	if err := checkJSONKeys(raw, reflect.TypeOf(dto.SendOrderDocumentRule{})); err != nil {
		var ke *jsonKeyError
		if errors.As(err, &ke) {
			reason := "is not a documentRule field (keys are case-sensitive; allowed: v, temporary, folder, counter)"
			if ke.Duplicate {
				reason = "is given more than once"
			} else if ke.TooDeep {
				reason = "is nested too deeply"
			}
			return nil, &hasavshevet.FieldError{Field: capEchoedField("documentRule/" + ke.Path), Reason: reason}
		}
	}
	var in dto.SendOrderDocumentRule
	if json.Unmarshal(raw, &in) != nil {
		return nil, &hasavshevet.FieldError{Field: "documentRule", Reason: "must be a JSON object"}
	}
	if string(in.V) != "1" {
		return nil, &hasavshevet.FieldError{Field: "documentRule/v", Reason: "must be 1, the documentRule version this connector reads"}
	}
	rule := &hasavshevet.DocumentRule{}
	for _, f := range []struct {
		name string
		raw  json.RawMessage
		dst  *string
	}{{"folder", in.Folder, &rule.Folder}, {"counter", in.Counter, &rule.Counter}} {
		if len(f.raw) == 0 || f.raw[0] != '"' || json.Unmarshal(f.raw, f.dst) != nil || *f.dst == "" {
			return nil, &hasavshevet.FieldError{Field: "documentRule/" + f.name, Reason: "is required: a key configured on this connector, as a string"}
		}
	}
	t, ok := parseFlag(in.Temporary)
	if !ok {
		return nil, &hasavshevet.FieldError{Field: "documentRule/temporary", Reason: `must be true or false (a JSON boolean, or one of the strings "true", "false", "1", "0")`}
	}
	rule.Temporary = t
	return rule, nil
}

// parseFlag reads documentRule.temporary (review R8) and customerItemNumbers
// (DIG-2927): absent or null is
// false; a JSON boolean; or — because the B2B casts only INT, FLOAT and
// BOOLEAN outbound values, and ERP-manager's boolean constant type is BOOL —
// a string that is exactly "true" or "false" in any case, "1" or "0". It is
// normalised here: the frozen rule keeps the boolean, so "true" and true are
// the same rule on a repeat. Anything else is refused, never guessed.
func parseFlag(raw json.RawMessage) (on, ok bool) {
	switch string(raw) {
	case "", "null", "false":
		return false, true
	case "true":
		return true, true
	}
	var s string
	if raw[0] != '"' || json.Unmarshal(raw, &s) != nil {
		return false, false
	}
	switch {
	case strings.EqualFold(s, "true") || s == "1":
		return true, true
	case strings.EqualFold(s, "false") || s == "0":
		return false, true
	}
	return false, false
}

// applyDocumentFields parses the optional document fields of the wire request
// into orderReq and validates them against the IMOVEIN widths. Each may be a
// JSON number or a string; absent and null keep today's value. Anything else
// — another kind of value, a sign, a fraction where a whole number belongs —
// fails the digit checks and is refused with the field's name.
func applyDocumentFields(orderReq *hasavshevet.OrderRequest, req dto.SendOrderRequest) *hasavshevet.FieldError {
	wholeNumber := parseWholeNumber
	if fe := wholeNumber("documentId", req.DocumentID, &orderReq.DocumentID); fe != nil {
		return fe
	}
	if fe := wholeNumber("warehouse", req.Warehouse, &orderReq.Warehouse); fe != nil {
		return fe
	}
	if s, given := wireNumberText(req.VatPercent); given {
		vat, err := hasavshevet.FormatVatPercent(s)
		if err != nil {
			var fe *hasavshevet.FieldError
			if errors.As(err, &fe) {
				return fe
			}
			return &hasavshevet.FieldError{Field: "vatPercent", Reason: "must be a VAT rate"}
		}
		orderReq.VatPercent = vat
	}
	if s, given := wireNumberText(req.Asmahta2); given {
		if !asciiDigits(s) {
			return &hasavshevet.FieldError{Field: "asmahta2", Reason: "must be digits only (the B2B cart id)"}
		}
		orderReq.Asmahta2 = s
	}
	on, ok := parseFlag(req.CustomerItemNumbers)
	if !ok {
		return &hasavshevet.FieldError{Field: "customerItemNumbers", Reason: "must be true or false"}
	}
	orderReq.CustomerItemNumbers = on
	if err := hasavshevet.ValidateDocumentFields(*orderReq); err != nil {
		var fe *hasavshevet.FieldError
		if errors.As(err, &fe) {
			return fe
		}
		return &hasavshevet.FieldError{Field: "body", Reason: err.Error()}
	}
	return nil
}

// parseWholeNumber reads an optional positive whole number (a JSON number or
// a string of ASCII digits) into dst. Absent and null leave dst alone; a sign,
// a fraction, 0 (it would read as "absent") or any other value is a
// *FieldError naming field.
func parseWholeNumber(field string, raw json.RawMessage, dst *int) *hasavshevet.FieldError {
	s, given := wireNumberText(raw)
	if !given {
		return nil
	}
	n, err := strconv.Atoi(s)
	if !asciiDigits(s) || err != nil || n == 0 {
		return &hasavshevet.FieldError{Field: field, Reason: "must be a positive whole number"}
	}
	*dst = n
	return nil
}

// wireNumberText is the text a field was sent as: a JSON string's value, or
// any other JSON value's literal ("31", "18.5", "true", "{}" — the callers'
// digit checks refuse what is not a number). given is false for an absent
// field or null.
func wireNumberText(raw json.RawMessage) (text string, given bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", false
	}
	var s string
	if raw[0] == '"' && json.Unmarshal(raw, &s) == nil {
		return s, true
	}
	return string(raw), true
}

func asciiDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// writeSendOrderError maps an Accept error to a status. Messages are fixed
// text: the errors name files under the data directory (the queue logs them)
// — except a *FieldError, the request's own fault (its rule's keys, a number
// the layout cannot hold), which names a field and never a value.
func writeSendOrderError(w http.ResponseWriter, err error) {
	var fe *hasavshevet.FieldError
	switch {
	case errors.As(err, &fe):
		respond.Error(w, http.StatusBadRequest, fe.Error(), "VALIDATION_ERROR", map[string]any{"field": fe.Field})
	case errors.Is(err, hasavshevet.ErrOrderIndexUnreadable):
		// Only ever this key's own entry: recovery skips other damaged files.
		respond.Error(w, http.StatusInternalServerError,
			"The order index entry for this historyId cannot be read; nothing was queued and no number given until a person repairs it — see the connector log",
			"ORDER_INDEX_UNREADABLE", nil)
	case errors.Is(err, hasavshevet.ErrQueueFull), errors.Is(err, hasavshevet.ErrQueueClosed):
		respond.Error(w, http.StatusServiceUnavailable,
			"Order queue full; try again later", "QUEUE_FULL", nil)
	case errors.Is(err, hasavshevet.ErrOrderCounterUnreadable):
		respond.Error(w, http.StatusServiceUnavailable,
			"The order counter (lastOrderNumber.json) cannot be read; no new order is accepted until a person repairs it — see the connector log",
			"ORDER_COUNTER_UNREADABLE", nil)
	// Plan 087.
	case errors.Is(err, hasavshevet.ErrDocumentRuleConflict):
		respond.Error(w, http.StatusConflict,
			"This historyId was accepted with another documentRule; the rule is fixed when the number is reserved — nothing was written",
			"DOCUMENT_RULE_CONFLICT", nil)
	case errors.Is(err, hasavshevet.ErrCounterExhausted):
		respond.Error(w, http.StatusServiceUnavailable,
			"The counter's next number is outside its range; nothing was reserved — retry with the same historyId once the range is widened",
			"COUNTER_EXHAUSTED", nil)
	case errors.Is(err, hasavshevet.ErrCounterMissing):
		respond.Error(w, http.StatusServiceUnavailable,
			"The counter's store does not exist; no new number is issued from it until a person restores or sets it — see the connector log",
			"COUNTER_MISSING", nil)
	case errors.Is(err, hasavshevet.ErrCounterRetired):
		respond.Error(w, http.StatusBadRequest, "documentRule/counter: the counter is retired and issues no new number",
			"VALIDATION_ERROR", map[string]any{"field": "documentRule/counter"})
	case errors.Is(err, hasavshevet.ErrImporterWritable):
		respond.Error(w, http.StatusServiceUnavailable,
			"The importer this order would run can be changed by accounts besides the administrators, and this connector is behind the link: it is not run — nothing was reserved; see the connector log",
			"IMPORTER_WRITABLE", nil)
	case errors.Is(err, hasavshevet.ErrFolderTestChanged):
		respond.Error(w, http.StatusServiceUnavailable,
			"The test flag of the folder this order was reserved for has changed since; it is not written there — nothing was written, the order stays retryable; see the connector log",
			"FOLDER_TEST_CHANGED", nil)
	case errors.Is(err, hasavshevet.ErrFolderWritable):
		respond.Error(w, http.StatusServiceUnavailable,
			"The folder this order goes to can be written by accounts besides the administrators, and this connector is behind the link: it writes nothing there until the folder is locked down and the service restarted — nothing was reserved; see the connector log",
			"FOLDER_WRITABLE", nil)
	case errors.Is(err, hasavshevet.ErrDocumentRuleInvalid):
		respond.Error(w, http.StatusBadRequest, "documentRule: names what this connector does not have",
			"VALIDATION_ERROR", map[string]any{"field": "documentRule"})
	default:
		respond.Error(w, http.StatusServiceUnavailable,
			"The order was not queued: the order index could not be written or recovered; nothing was reserved — retry with the same historyId (see the connector log)",
			"ORDER_NOT_QUEUED", nil)
	}
}

// joinStrings joins string slices with ", " separator.
func joinStrings(ss []string) string {
	out := ""
	for i, s := range ss {
		if i > 0 {
			out += ", "
		}
		out += s
	}
	return out
}

// itoa converts an int to its decimal string representation.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	pos := len(buf)
	for n > 0 {
		pos--
		buf[pos] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		pos--
		buf[pos] = '-'
	}
	return string(buf[pos:])
}

// applyOrderHeader parses the optional "header" object (DIG-1315) into orderReq
// and validates it against the IMOVEIN widths. It returns the keys the
// connector will write — nil when the request carried no header (absent or
// null), so the answer keeps its old shape — or a *FieldError naming
// "header" or "header/<key>". A key that is not a header field, given twice
// or in another case is refused, never ignored: a dropped key is a field the
// caller believes was written. Values are never echoed.
func applyOrderHeader(orderReq *hasavshevet.OrderRequest, raw json.RawMessage) (applied []string, fe *hasavshevet.FieldError) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if err := checkJSONKeys(raw, reflect.TypeOf(dto.SendOrderHeader{})); err != nil {
		var ke *jsonKeyError
		if errors.As(err, &ke) {
			reason := "is not a header field (keys are case-sensitive; allowed: " + strings.Join(hasavshevet.HeaderFieldNames(), ", ") + ")"
			if ke.Duplicate {
				reason = "is given more than once"
			} else if ke.TooDeep {
				reason = "is nested too deeply"
			}
			return nil, &hasavshevet.FieldError{Field: capEchoedField("header/" + ke.Path), Reason: reason}
		}
	}
	var values map[string]json.RawMessage
	if raw[0] != '{' || json.Unmarshal(raw, &values) != nil {
		return nil, &hasavshevet.FieldError{Field: "header", Reason: "must be a JSON object"}
	}

	h := &hasavshevet.OrderHeader{}
	for _, name := range hasavshevet.HeaderFieldNames() {
		v, ok := values[name]
		if !ok || len(v) == 0 || string(v) == "null" {
			continue
		}
		var text string
		switch {
		case v[0] == '"':
			if json.Unmarshal(v, &text) != nil {
				return nil, &hasavshevet.FieldError{Field: "header/" + name, Reason: "must be a string or a number"}
			}
		case v[0] == '-' || (v[0] >= '0' && v[0] <= '9'):
			text = string(v) // a JSON number, written as sent
		default:
			return nil, &hasavshevet.FieldError{Field: "header/" + name, Reason: "must be a string or a number"}
		}
		if strings.TrimSpace(text) == "" {
			continue // blank = not set, like absent
		}
		h.SetHeaderField(name, text)
	}
	if err := hasavshevet.ValidateHeader(h); err != nil {
		var hfe *hasavshevet.FieldError
		if errors.As(err, &hfe) {
			return nil, hfe
		}
		return nil, &hasavshevet.FieldError{Field: "header", Reason: err.Error()}
	}
	if !h.IsEmpty() {
		orderReq.Header = h
	}
	return h.Applied(), nil
}
