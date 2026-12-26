package digiviews

import (
	"fmt"
	"strings"
)

// The keys a read sets in SESSION_CONTEXT, read-only, before it becomes digi_reader. Every one is needed: a view gives
// no row when one it uses is missing. The lists are comma lists without spaces ("1,3,11").
// Set each through an nvarchar(4000) variable: sp_set_session_context refuses the type the driver gives an empty text.
const (
	// KeyAccount is the one account the read is for: a buyer's own, or the customer a rep acts for.
	KeyAccount = "digi.account"
	// KeyViews is the views this caller may read, by name. A view that is not named gives no row, whatever the text asks.
	KeyViews = "digi.views"
	// KeyDocTypes is the document types (Stock.DocumentID) this caller may see.
	KeyDocTypes = "digi.doc_types"
	// KeySalesTypes is the document types a purchase is counted from, the ones that take it back included.
	KeySalesTypes = "digi.sales_types"
	// KeyOppositeTypes is the document types that take goods or money back: credit notes and returns. The company issues
	// one on a cancelled document's lines, and one for a real return. "" says the company has none.
	KeyOppositeTypes = "digi.opposite_types"
	// KeyItemGroups is the item groups (Items.SortGroup) the shop sells.
	KeyItemGroups = "digi.item_groups"
)

// Shipped is this release's catalog: the views of one buyer, or of a rep acting for one customer (TE.23).
//
// Nothing here is a company's own. What differs between companies comes in the keys. A column whose showing is not
// decided is in no view at all, because a column that is only cut from the answer can still be filtered and summed on:
// cost and margin, card notes, the credit limit, stock quantities, guarantees, every price rule, and a document's
// free-text remarks.
//
// A changed text needs a new version: testdata/shipped.sql holds the text of this one.
var Shipped = Catalog{Version: "0.1.0", Views: []View{
	masked("account_card", "dbo.Accounts AS a", "a.AccountKey = "+account,
		"a.AccountKey", "a.FullName", "a.City"),
	masked("account_balance", "dbo.Accounts AS a", "a.AccountKey = "+account,
		"a.AccountKey", "a.Balance"),

	masked("account_docs", "dbo.Stock AS s", document,
		"s.ID", "s.DocumentID", "s.DocNumber", "s.ValueDate", "s.DueDate", "s.Reference", "s.Currency",
		opposite+" AS is_opposite", "s.TFtal", beforeVAT+" AS before_vat"),
	masked("account_doc_lines", "dbo.StockMoves AS m INNER JOIN dbo.Stock AS s ON s.ID = m.StockID", document,
		"m.ID", "m.StockID", "s.DocumentID", "m.LineNum", "m.ItemKey", "m.ItemName", "m.Quantity", "m.Price", "m.DiscountPrc", "m.TFtal",
		// Closed by hand (2): what was still to supply is void.
		"CASE WHEN m.Status = 1 THEN m.SupplyQuantity ELSE 0 END AS to_supply", "m.BaseMoveID"),
	masked("account_purchases", "dbo.StockMoves AS m INNER JOIN dbo.Stock AS s ON s.ID = m.StockID INNER JOIN dbo.Items AS i ON i.ItemKey = m.ItemKey",
		document+"\n  AND "+in(KeySalesTypes, "s.DocumentID")+"\n  AND "+soldItem,
		"m.StockID", "s.DocumentID", "s.DocNumber", "s.ValueDate", "m.ItemKey", "i.ItemName", "i.SortGroup",
		"CASE WHEN "+opposite+" = 1 THEN -m.Quantity ELSE m.Quantity END AS quantity",
		"CASE WHEN "+opposite+" = 1 THEN -1 ELSE 1 END * m.TFtal * (1 - ISNULL(s.DiscountPrc, 0) / 100.0) AS before_vat"),
	masked("account_cheques", "dbo.Cheqs AS c INNER JOIN dbo.Stock AS s ON s.ID = c.StockID", "c.AccKey = "+account+"\n  AND "+document,
		"c.ID", "c.StockID", "c.ValueDate", "c.SuF", "c.BadCheqFlag"),

	// The account card and its open items are the ERP's own books: a cancelled invoice and the credit that answers it are
	// both there, as they are on the card the company prints. Without them the entries would not add up to the balance on
	// a day between the two.
	masked("account_ledger", "dbo.JurnalTransMoves AS m INNER JOIN dbo.JurnalTrans AS j ON j.TransID = m.TransID", "m.AccountKey = "+account+" AND j.Status = 1",
		"m.ID", "j.TransID", "j.ValueDate", "j.DueDate", "j.Referance", "j.TransType", "m.DebitCredit", "m.SuF", "m.FullMatch"),
	masked("account_open_items", "dbo.VOPENJURNALMATCH AS o", "o.AACCOUNTKEY = "+account+" AND o.OPENSUF <> 0",
		"o.JTID", "o.JTVALUEDATE", "o.JTDUEDATE", "o.JTREF", "o.JTTRANSTYPE", "o.JTMDEBITCREDIT", "o.JTMSUF", "o.OPENSUF"),

	masked("items", "dbo.Items AS i", soldItem,
		"i.ItemKey", "i.ItemName", "i.SortGroup", "i.SalesUnit"),
	masked("doc_types", "dbo.DocumentsDef AS d", in(KeyDocTypes, "d.DocumentID"),
		"d.DocumentID", "d.DocName", "CASE WHEN "+in(KeyOppositeTypes, "d.DocumentID")+" THEN 1 ELSE 0 END AS is_opposite"),
}}

// account is the caller's account in the type of the ERP's account columns, so that a read can seek on them. A value
// that would change on the way (too long, or a letter the code page lacks) is no account, not another one's.
var account = func() string {
	v := "CONVERT(nvarchar(4000), SESSION_CONTEXT(N'" + KeyAccount + "'))"
	k := "CONVERT(varchar(15), " + v + ")"
	return "CASE WHEN LEN(" + v + ") > 0 AND CONVERT(nvarchar(4000), " + k + ") COLLATE Latin1_General_BIN2 = " + v + " COLLATE Latin1_General_BIN2 THEN " + k + " END"
}()

// document is what every view of documents holds: the account's, issued, of a type the caller may see, and neither a
// cancelled document nor the one that answers it. An order built on a cancelled quote is no answer to it: only an
// opposite type is.
var document = "s.AccountKey = " + account + `
  AND s.Status = 1
  AND ISNULL(s.DocCancel, 0) = 0
  AND ` + in(KeyDocTypes, "s.DocumentID") + `
  AND SESSION_CONTEXT(N'` + KeyOppositeTypes + `') IS NOT NULL
  AND NOT (` + in(KeyOppositeTypes, "s.DocumentID") + ` AND EXISTS (SELECT 1 FROM dbo.StockMoves AS l
    INNER JOIN dbo.StockMoves AS b ON b.ID = l.BaseMoveID
    INNER JOIN dbo.Stock AS x ON x.ID = b.StockID
    WHERE l.StockID = s.ID AND x.DocCancel <> 0))`

// beforeVAT: a header keeps the sums of its lines before its own discount, the ones without VAT apart.
const beforeVAT = "(ISNULL(s.TFtalVat, 0) + ISNULL(s.TFtalVatFree, 0)) * (1 - ISNULL(s.DiscountPrc, 0) / 100.0)"

var (
	opposite = "CASE WHEN " + in(KeyOppositeTypes, "s.DocumentID") + " THEN 1 ELSE 0 END"
	soldItem = "ISNULL(i.Dumi, 0) = 0 AND " + in(KeyItemGroups, "i.SortGroup")
)

// in is true when the number in column is in the key's list.
func in(key, column string) string {
	return listed(key, "CONVERT(varchar(11), "+column+")")
}

func listed(key, text string) string {
	return "CHARINDEX(',' + " + text + " + ',', ',' + CONVERT(varchar(8000), SESSION_CONTEXT(N'" + key + "')) + ',') > 0"
}

// masked is a view of the rows where holds. Its columns are read through the same condition, and are NULL in every
// other row: the server may try a condition of the caller's text on a row before it drops the row, and an error that
// this raises would tell what the row holds.
func masked(name, from, where string, columns ...string) View {
	where = listed(KeyViews, "'"+name+"'") + "\n  AND " + where
	var b strings.Builder
	fmt.Fprintf(&b, "CREATE VIEW %s.%s AS\nSELECT ", Schema, name)
	for i, c := range columns {
		value, as, named := strings.Cut(c, " AS ")
		if !named {
			_, as, _ = strings.Cut(c, ".")
		}
		if i > 0 {
			b.WriteString(",\n  ")
		}
		fmt.Fprintf(&b, "CASE WHEN k.ok = 1 THEN %s END AS %s", value, as)
	}
	fmt.Fprintf(&b, "\nFROM %s\nCROSS APPLY (SELECT CASE WHEN %s\n  THEN 1 ELSE 0 END AS ok) AS k\nWHERE %s", from, where, where)
	return View{Name: name, SQL: b.String()}
}
