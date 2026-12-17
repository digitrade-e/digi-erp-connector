package hasavshevet

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// The sending agent (header.agent, DIG-2924) comes from the shop, where a
// user may carry a code Hashavshevet never had (a manager's, an office
// user's). Such an order keeps the account's own agent: an unknown code is
// never written, and it never stops the order. A code is known when an
// account or a document in the company's database carries it.

// agentReader answers whether the company knows an agent code; a seam for tests.
type agentReader interface {
	agentKnown(ctx context.Context, code string) (bool, error)
}

type sqlAgents struct {
	db     *sql.DB
	dbName string // IsSafeDBName-checked before it is bracket-quoted
}

// agentKnown asks the accounts first: Stock is the large table, read only for
// a code no account carries.
func (r sqlAgents) agentKnown(ctx context.Context, code string) (bool, error) {
	for _, table := range []string{"Accounts", "Stock"} {
		var one int
		err := r.db.QueryRowContext(ctx, agentKnownQuery(r.dbName, table), sql.Named("agent", code)).Scan(&one)
		if err == nil {
			return true, nil
		}
		if err != sql.ErrNoRows {
			return false, err
		}
	}
	return false, nil
}

func agentKnownQuery(dbName, table string) string {
	return fmt.Sprintf(`SELECT TOP 1 1 FROM [%s].[dbo].[%s] WHERE Agent = @agent`, dbName, table)
}

// agentReadTimeout: the read runs on the single order worker.
const agentReadTimeout = 10 * time.Second

func (s *Sender) agentReader() agentReader {
	if s.agents != nil {
		return s.agents
	}
	dbName := strings.TrimSpace(s.cfg.DB.Database)
	if s.db == nil || dbName == "" || !IsSafeDBName(dbName) {
		return nil
	}
	return sqlAgents{db: s.db, dbName: dbName}
}

// withKnownAgent returns req as it came when its header.agent may be written,
// else a copy without it, so the account's own agent stays. The caller's
// header is never changed.
func (s *Sender) withKnownAgent(ctx context.Context, orderNum int64, req OrderRequest, accountAgent string) OrderRequest {
	if req.Header == nil {
		return req
	}
	code := strings.TrimSpace(req.Header.Agent)
	if code == "" || code == strings.TrimSpace(accountAgent) {
		return req
	}
	why := "no database to check it in"
	if r := s.agentReader(); r != nil {
		ctx, cancel := context.WithTimeout(ctx, agentReadTimeout)
		defer cancel()
		known, err := r.agentKnown(ctx, code)
		if known && err == nil {
			return req
		}
		why = "no account or document carries it"
		if err != nil {
			why = fmt.Sprintf("it could not be checked: %v", err)
		}
	}
	s.log.Warn(fmt.Sprintf("order %d: the sending agent's code %q is not written (%s); the account's agent stays", orderNum, code, why))
	header := *req.Header
	header.Agent = ""
	req.Header = &header
	return req
}
