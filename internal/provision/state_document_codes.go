package provision

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/digitrade-e/digi-erp-connector/internal/config"
	"github.com/digitrade-e/digi-erp-connector/internal/erp/hasavshevet"
	"github.com/digitrade-e/digi-erp-connector/internal/queries"
)

// The company's document codes in state (digi-mcp G-291): state {"documentCodes": true} reads, in the company
// database this box reads, every Hashavshevet-6 code the company maps (DocumentsDefV6) with the document type it
// becomes and that type's kind flags (DocumentsDef), and its AgentDocComrade: the type an import that issues creates
// instead, or -1 for a code the importer refuses — hasavshevet.ReadDocumentCodes. It is what tells, before the
// first order, that the code an order would carry (documentId, or the connector's own 30 / 32 / 40 / 74) is this
// company's order, quote or return and not another document: a code that exists but names another type imports with
// no error. One fixed SELECT of configuration with the box's own login — no statement, name or number from the
// caller, no document, account or person — asked of the box that holds the database (on a split install not the one
// that writes the files), and it stores nothing.

// documentCodesTimeout bounds the read: one small join.
const documentCodesTimeout = 15 * time.Second

// StateDocumentCodes is state's documentCodes block.
type StateDocumentCodes struct {
	// Database is the company database read: config.yaml's db.database, the one the importer writes into.
	Database string `json:"database,omitempty"`
	// Detail says why the codes were not read; empty when they were (codes is then the company's whole list,
	// unless truncated). Fixed text, never the driver's.
	Detail string `json:"detail,omitempty"`
	// NoDatabase: this box is configured with no database at all (a split install's writer), so the codes are the
	// other box's to answer — said apart from Detail's words, for a caller that then asks that box.
	NoDatabase bool `json:"noDatabase,omitempty"`
	// Untrusted is always true: the names are the company's own text.
	Untrusted bool `json:"untrusted"`
	hasavshevet.DocumentCodes
}

func stateDocumentCodes(ctx context.Context, env Env, cfg *config.Config) *StateDocumentCodes {
	out := &StateDocumentCodes{Untrusted: true, DocumentCodes: hasavshevet.DocumentCodes{Codes: []hasavshevet.DocumentCode{}}}
	conn, dbName, detail := companyDB(env, cfg)
	out.Database = dbName
	if conn == nil {
		out.Detail = detail
		out.NoDatabase = cfg != nil && cfg.ERP == config.ERPHasavshevet &&
			(strings.TrimSpace(cfg.DB.Host) == "" || strings.TrimSpace(cfg.DB.Database) == "")
		return out
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(ctx, documentCodesTimeout)
	defer cancel()
	got, err := conn.DocumentCodes(ctx, dbName)
	if err != nil {
		out.Detail = documentCodesFailure(ctx, err)
		return out
	}
	if got.Codes == nil {
		got.Codes = []hasavshevet.DocumentCode{}
	}
	out.DocumentCodes = got
	return out
}

// documentCodesFailure names a failed read by its class. A driver's text is never echoed: it can carry the DSN, a
// server's name or a row's value.
func documentCodesFailure(ctx context.Context, err error) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "the document codes were not read within 15 s"
	}
	switch queries.SQLErrorClass(err) {
	case queries.SQLErrorObjectNotFound:
		return "this database has no DocumentsDefV6 or DocumentsDef table: is it a Hashavshevet company database?"
	case queries.SQLErrorColumnNotFound:
		return "DocumentsDefV6 or DocumentsDef lacks a column this build reads"
	case queries.SQLErrorPermissionDenied:
		return "this box's login may not read DocumentsDefV6 and DocumentsDef"
	}
	return "the document codes cannot be read"
}
