package mssqltest

import (
	"fmt"
	"math"
	"math/rand/v2"
	"time"
)

// The seed's fixed points. A changed one changes testdata/hashes.txt with it.
const seedNumber = 20261226

// Today is the day the seed ends on. Nothing in it is dated later.
var Today = time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)

// The document types of the seed (dbo.DocumentsDef.DocumentID).
const (
	DocInvoice = 1  // writes the journal and takes stock out
	DocCredit  = 3  // the invoice's opposite: the journal the other way, stock in
	DocOrder   = 11 // a customer's order: no journal, no stock
	DocOpening = 31 // stock in, no journal
	DocReceipt = 40 // a payment: the journal, no line, and its cheques
)

// What a row's Status says.
const (
	StatusDraft    = 0
	StatusPosted   = 1
	StatusReplaced = 2
)

// SalesAccount is the other side of every invoice in the journal.
const SalesAccount = "90001"

// CashAccount is the other side of every receipt.
const CashAccount = "90002"

// Accounts with an invoice that are no customers: a supplier, of another group, and a dummy of the customers' group (1).
const (
	SupplierAccount = "5001"
	DummyAccount    = "9999"
)

// What the shop does not sell: a dummy item of a group it sells, and an item of another group. Its groups are 1 to 3.
const (
	DummyItem = "IT-901"
	OtherItem = "IT-902"
)

// table is one table's rows, in the order they are inserted.
type table struct {
	name    string
	columns []string
	rows    [][]any
}

func (t *table) add(values ...any) {
	if len(values) != len(t.columns) {
		panic(fmt.Sprintf("mssqltest: %s has %d columns, got %d values", t.name, len(t.columns), len(values)))
	}
	t.rows = append(t.rows, values)
}

// seed makes every table's rows from one fixed seed. It invents all of them: the names are words, not people.
//
// What a view must get right is in it: a cancelled invoice and the credit note that answers it, a draft that is in no
// journal, an order replaced by a second document with the same number, two accounts whose keys begin alike, a name in
// Hebrew with quotes, a customer with no document at all, a discount on a whole document, items the shop does not sell,
// a real return beside the cancellations, accounts that are no customers, and a cheque that is on a cancelled receipt and on the one that replaced it.
func seed() []*table {
	r := rand.New(rand.NewPCG(seedNumber, 0))
	accounts := &table{name: "Accounts", columns: []string{"ID", "AccountKey", "FullName", "SortGroup", "City", "Agent", "Balance", "MaxObligo", "obligoDelivery", "obligolaybuy", "CreditTermsCode", "Dumi"}}
	items := &table{name: "Items", columns: []string{"ID", "ItemKey", "ItemName", "SortGroup", "Price", "Currency", "SalesUnit", "BarCode", "Dumi"}}
	listNames := &table{name: "PriceListNames", columns: []string{"PriceListID", "PriceListName"}}
	lists := &table{name: "PriceLists", columns: []string{"ID", "ItemKey", "Price", "CurrencyCode", "PriceListNumber", "DatF"}}
	notes := &table{name: "ExtraNotes", columns: []string{"ID", "KeF", "Note", "ItemFlag", "NoteID"}}
	defs := &table{name: "DocumentsDef", columns: []string{"DocumentID", "DocName", "UpdatFJurnal", "SalesDoc", "ForseenOrder", "StockUpdate", "StockInOut"}}
	stock := &table{name: "Stock", columns: []string{"ID", "DocumentID", "DocNumber", "Status", "AccountKey", "AccountName", "ValueDate", "DueDate", "TFtal", "TFtalVat", "TFtalVatFree", "DiscountPrc", "VatPrc", "Reference", "Remarks", "Warehouse", "Agent", "Currency", "DocCancel"}}
	moves := &table{name: "StockMoves", columns: []string{"ID", "StockID", "DocumentID", "LineNum", "ItemKey", "ItemName", "Warehouse", "Status", "Price", "Quantity", "SupplyQuantity", "DiscountPrc", "TFtal", "BaseMoveID"}}
	cheques := &table{name: "Cheqs", columns: []string{"ID", "StockID", "AccKey", "SuF", "ValueDate", "BadCheqFlag"}}
	trans := &table{name: "JurnalTrans", columns: []string{"TransID", "TransType", "Referance", "Description", "ValueDate", "DueDate", "Status", "StockID", "suF"}}
	sides := &table{name: "JurnalTransMoves", columns: []string{"ID", "TransID", "AccountKey", "DebitCredit", "SuF", "FullMatch"}}

	defs.add(DocInvoice, "חשבונית מס", 1, 1, 0, -1, 1)
	defs.add(DocCredit, "חשבונית זיכוי", 1, 1, 0, 1, 0)
	defs.add(DocOrder, "הזמנת לקוח", 0, 1, -1, 0, 1)
	defs.add(DocOpening, "יתרת פתיחה", 0, 0, 0, 1, 0)
	defs.add(DocReceipt, "קבלה", 1, 0, 0, 0, 0)

	// 1001 and 10011: one key is the beginning of the other.
	customers := []struct {
		key, name, city string
	}{
		{"1001", `לקוח "אלף" בע"מ`, "חיפה"},
		{"10011", "לקוח בית", "חיפה"},
		{"1002", "Customer's Three", "תל אביב"},
		{"1003", "לקוח דלת", "אילת"},
		{"1004", "לקוח ללא מסמכים", ""},
		{SupplierAccount, "ספק", "חולון"},
		{DummyAccount, "חשבון דמה", ""},
	}
	balance := map[string]int{}
	type product struct {
		key, name string
		price     int // agorot
	}
	var products []product
	colours := []string{"אדום", "כחול", "ירוק", "לבן"}
	for i := range 12 {
		p := product{fmt.Sprintf("IT-%03d", i+1), fmt.Sprintf("פריט %d %s", i+1, colours[i%len(colours)]), 500 + r.IntN(20000)}
		products = append(products, p)
		items.add(i+1, p.key, p.name, 1+i%3, shekels(p.price), `ש"ח`, "יח", fmt.Sprintf("729000000%04d", i+1), 0)
		for list := range 2 {
			lists.add(len(lists.rows)+1, p.key, shekels(p.price*(100-10*list)/100), `ש"ח`, list+1, Today.AddDate(-1, 0, 0))
		}
	}
	items.add(len(items.rows)+1, DummyItem, "הובלה", 1, 50, `ש"ח`, "יח", nil, 1)
	items.add(len(items.rows)+1, OtherItem, "ציוד משרדי", 9, 20, `ש"ח`, "יח", nil, 0)
	listNames.add(1, "מחירון רגיל")
	listNames.add(2, "מחירון סיטונאי")

	type line struct {
		item       int
		quantity   int
		discount   int
		id, baseID int
	}
	type document struct {
		id, kind, number, status, customer int
		date                               time.Time
		lines                              []line
	}
	products = append(products, product{DummyItem, "הובלה", 5000}, product{OtherItem, "ציוד משרדי", 2000})
	const sold = 12 // the first ones: the documents the loop makes hold no others
	post := func(d *document, kind string, sum int, debit, credit string, matched int) {
		id := len(trans.rows) + 1
		trans.add(id, kind, d.number, customers[d.customer].name, d.date, d.date.AddDate(0, 1, 0), StatusPosted, d.id, shekels(sum))
		for side, account := range []string{credit, debit} { // DebitCredit: 0 credit, 1 debit
			sides.add(len(sides.rows)+1, id, account, side, shekels(sum), matched)
			balance[account] += sum * (1 - 2*side)
		}
	}
	write := func(d *document, cancelled int) (sum int) {
		key, name, discount := "", "", 0
		if d.customer >= 0 {
			key, name = customers[d.customer].key, customers[d.customer].name
		}
		if d.customer == 1 {
			discount = 10 // on the whole document
		}
		net := 0
		for i := range d.lines {
			l := &d.lines[i]
			l.id = len(moves.rows) + 1
			p := products[l.item]
			total := p.price * l.quantity * (100 - l.discount) / 100
			net += total
			var base any
			if l.baseID != 0 {
				base = l.baseID
			}
			moves.add(l.id, d.id, d.kind, i+1, p.key, p.name, 1, d.status, shekels(p.price), l.quantity, l.quantity, l.discount, shekels(total), base)
		}
		// The header keeps its lines' sum before its own discount and before VAT, and its total after both.
		sum = int(math.Round(float64(net*(100-discount)) / 100 * 1.18))
		stock.add(d.id, d.kind, d.number, d.status, key, name, d.date, d.date.AddDate(0, 1, 0), shekels(sum), shekels(net), 0, discount, 18, d.number, "", 1, 1, `ש"ח`, cancelled)
		if d.status == StatusPosted && d.kind == DocInvoice {
			post(d, "חשמ", sum, key, SalesAccount, 0)
		}
		if d.status == StatusPosted && d.kind == DocCredit {
			post(d, "חשמ", sum, SalesAccount, key, 0)
		}
		return sum
	}
	next := map[int]int{DocInvoice: 5001, DocCredit: 7001, DocOrder: 100001, DocOpening: 1, DocReceipt: 9001}
	make := func(kind, status, customer int, date time.Time) *document {
		d := &document{id: len(stock.rows) + 1, kind: kind, number: next[kind], status: status, customer: customer, date: date}
		next[kind]++
		first := r.IntN(sold)
		for i := range 1 + r.IntN(4) {
			d.lines = append(d.lines, line{item: (first + i) % sold, quantity: 1 + r.IntN(9), discount: 5 * r.IntN(3)})
		}
		return d
	}

	opening := &document{id: 1, kind: DocOpening, number: next[DocOpening], status: StatusPosted, customer: -1, date: Today.AddDate(-1, 0, 0)}
	for i := range sold {
		opening.lines = append(opening.lines, line{item: i, quantity: 1000})
	}
	write(opening, 0)
	for n := range 60 {
		c := n % 4 // the fifth customer has no document
		date := Today.AddDate(0, 0, n*6-360)
		order := make(DocOrder, StatusPosted, c, date)
		if n%20 == 7 { // replaced: the changed order carries the same number
			order.status = StatusReplaced
			write(order, 0)
			changed := *order
			changed.id, changed.status = len(stock.rows)+1, StatusPosted
			changed.lines = append([]line(nil), order.lines...)
			changed.lines[0].quantity++
			order = &changed
		}
		write(order, 0)
		invoice := make(DocInvoice, StatusPosted, c, date.AddDate(0, 0, 1))
		invoice.lines = append([]line(nil), order.lines...)
		for i := range invoice.lines {
			invoice.lines[i].baseID = order.lines[i].id
		}
		if n%15 != 4 {
			write(invoice, 0)
			continue
		}
		// Cancelled: the invoice stays posted, is marked, and a credit note built on its lines answers it.
		write(invoice, 1)
		credit := make(DocCredit, StatusPosted, c, date.AddDate(0, 0, 2))
		credit.lines = append([]line(nil), invoice.lines...)
		for i := range credit.lines {
			credit.lines[i].baseID = invoice.lines[i].id
		}
		write(credit, 0)
	}
	for c := range 2 {
		write(make(DocInvoice, StatusDraft, c, Today), 0)
	}

	// Lines the shop does not sell, beside one it does.
	mixed := make(DocInvoice, StatusPosted, 0, Today.AddDate(0, 0, -9))
	mixed.lines = []line{{item: 0, quantity: 10}, {item: sold, quantity: 1}, {item: sold + 1, quantity: 2}}
	write(mixed, 0)
	// A real return: a credit note on a line of an invoice that stands.
	returned := make(DocCredit, StatusPosted, 0, Today.AddDate(0, 0, -5))
	returned.lines = []line{{item: 0, quantity: 3, baseID: mixed.lines[0].id}}
	write(returned, 0)
	// A receipt that was cancelled, and the one that replaced it, with the same cheque; then another customer's, which
	// came back.
	for i, c := range []struct{ customer, cancelled, bad int }{{0, 1, 0}, {0, 0, 0}, {1, 0, 1}} {
		d := &document{id: len(stock.rows) + 1, kind: DocReceipt, number: next[DocReceipt], customer: c.customer, date: Today.AddDate(0, 0, -3)}
		next[DocReceipt]++
		key := customers[c.customer].key
		stock.add(d.id, d.kind, d.number, StatusPosted, key, customers[c.customer].name, d.date, d.date, 100, 0, 0, 0, 18, d.number, "", 1, 1, `ש"ח`, c.cancelled)
		cheques.add(i+1, d.id, key, 100, Today.AddDate(0, 1, 0), c.bad)
		if c.cancelled == 0 {
			post(d, "קבל", 10000, CashAccount, key, i%2)
		}
	}

	for _, c := range []int{5, 6} {
		write(make(DocInvoice, StatusPosted, c, Today.AddDate(0, 0, -7)), 0)
	}

	for i, c := range customers {
		group, dummy := 1, 0
		if c.key == SupplierAccount {
			group = 3
		}
		if c.key == DummyAccount {
			dummy = 1
		}
		accounts.add(i+1, c.key, c.name, group, c.city, 1+i%2, shekels(balance[c.key]), 10000*(i+1), 0, 0, 1, dummy)
		notes.add(i+1, c.key, fmt.Sprintf("הערה %d", i+1), 0, 1)
	}
	accounts.add(len(customers)+1, SalesAccount, "הכנסות", 2, "", nil, shekels(balance[SalesAccount]), nil, nil, nil, nil, 0)
	accounts.add(len(customers)+2, CashAccount, "קופה", 2, "", nil, shekels(balance[CashAccount]), nil, nil, nil, nil, 0)

	return []*table{accounts, items, listNames, lists, notes, defs, stock, moves, trans, sides, cheques}
}

func shekels(agorot int) float64 { return float64(agorot) / 100 }
