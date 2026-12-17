package hasavshevet

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The customer's own item number (DIG-2927): Hashavshevet keeps, per account
// and item, the number that customer knows the item by (AlterKeys, "מספר
// חליפי"), and an order line carries it in AlterNum — IMOVEIN line31 "מפתח
// חליפי". An order that asks for it (customerItemNumbers, per-tenant
// erp-manager config) gets each line's number looked up here. It adds to the
// order and never stops it: no number, no database or a failed read leaves
// the field blank, as before.

// customerItemNumberReader reads the numbers; a seam for tests.
type customerItemNumberReader interface {
	// customerItemNumbers returns every number of these items for the account,
	// its own before the ones of the account it is assigned to
	// (Accounts.AssignKey), each group in ascending order.
	customerItemNumbers(ctx context.Context, accountKey string, itemKeys []string) ([]customerItemNumber, error)
}

type customerItemNumber struct{ ItemKey, Number string }

type sqlCustomerItemNumbers struct {
	db     *sql.DB
	dbName string // IsSafeDBName-checked before it is bracket-quoted
}

func (r sqlCustomerItemNumbers) customerItemNumbers(ctx context.Context, accountKey string, itemKeys []string) ([]customerItemNumber, error) {
	var out []customerItemNumber
	for start := 0; start < len(itemKeys); start += precheckItemBatch {
		batch := itemKeys[start:min(start+precheckItemBatch, len(itemKeys))]
		names := make([]string, len(batch))
		args := []any{sql.Named("account", accountKey)}
		for i, k := range batch {
			names[i] = "@k" + strconv.Itoa(i)
			args = append(args, sql.Named("k"+strconv.Itoa(i), k))
		}
		rows, err := r.db.QueryContext(ctx, customerItemNumbersQuery(r.dbName, strings.Join(names, ", ")), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var item, number sql.NullString
			if err := rows.Scan(&item, &number); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, customerItemNumber{ItemKey: item.String, Number: number.String})
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func customerItemNumbersQuery(dbName, items string) string {
	return fmt.Sprintf(`SELECT k.ItemKey, k.AlterKey FROM [%[1]s].[dbo].[AlterKeys] k
WHERE k.ItemKey IN (%[2]s) AND (k.AccountKey = @account
 OR k.AccountKey = (SELECT TOP 1 a.AssignKey FROM [%[1]s].[dbo].[Accounts] a WHERE a.AccountKey = @account))
ORDER BY CASE WHEN k.AccountKey = @account THEN 0 ELSE 1 END, k.ItemKey, k.AlterKey`, dbName, items)
}

// customerItemNumbersTimeout: the read runs on the single order worker.
const customerItemNumbersTimeout = 10 * time.Second

func (s *Sender) customerItemNumberReader() customerItemNumberReader {
	if s.itemNumbers != nil {
		return s.itemNumbers
	}
	dbName := strings.TrimSpace(s.cfg.DB.Database)
	if s.db == nil || dbName == "" || !IsSafeDBName(dbName) {
		return nil
	}
	return sqlCustomerItemNumbers{db: s.db, dbName: dbName}
}

// customerItemNumberFits: whole within the field, and only the characters a
// line note may carry (lineNoteAllowed: any other breaks the BAT import).
func customerItemNumberFits(number string) bool {
	for _, r := range number {
		if !lineNoteAllowed(r) {
			return false
		}
	}
	return utf8.RuneCountInString(number) <= imoveInFieldLengths["line31"]
}

// addCustomerItemNumbers fills each move's AlterNum: the first number that
// is not blank and fits the field whole — a cut number is another item's.
func (s *Sender) addCustomerItemNumbers(ctx context.Context, orderNum int64, accountKey string, moves []stockMove) {
	r := s.customerItemNumberReader()
	if r == nil {
		s.log.Warn(fmt.Sprintf("order %d: no database to read the customer's item numbers from; line31 left blank", orderNum))
		return
	}
	var keys []string
	seen := map[string]bool{}
	for _, m := range moves {
		if k := strings.TrimSpace(m.ItemKey); k != "" && !seen[strings.ToUpper(k)] {
			seen[strings.ToUpper(k)] = true
			keys = append(keys, k)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, customerItemNumbersTimeout)
	defer cancel()
	found, err := r.customerItemNumbers(ctx, strings.TrimSpace(accountKey), keys)
	if err != nil {
		s.log.Warn(fmt.Sprintf("order %d: the customer's item numbers are not readable (%v); line31 left blank", orderNum, err))
		return
	}
	numbers := map[string]string{}
	for _, f := range found {
		item, number := strings.ToUpper(strings.TrimSpace(f.ItemKey)), strings.TrimSpace(f.Number)
		if number == "" || numbers[item] != "" {
			continue
		}
		if !customerItemNumberFits(number) {
			s.log.Warn(fmt.Sprintf("order %d: a customer item number is left out: line31 takes at most %d letters, digits, spaces and . , - / ( ) + :", orderNum, imoveInFieldLengths["line31"]))
			continue
		}
		numbers[item] = number
	}
	filled := 0
	for i := range moves {
		if n := numbers[strings.ToUpper(strings.TrimSpace(moves[i].ItemKey))]; n != "" {
			moves[i].AlterNum = n
			filled++
		}
	}
	s.log.Info(fmt.Sprintf("order %d: customer item numbers on %d of %d lines", orderNum, filled, len(moves)))
}
