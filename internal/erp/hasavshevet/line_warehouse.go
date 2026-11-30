package hasavshevet

import (
	"fmt"
	"strconv"
)

// lineWarehouseLine is the IMOVEIN field a line's own warehouse is written to
// (DIG-1741): 72, מחסן בתנועה, the stock move's warehouse, 9 digits. The
// document's warehouse (line12, מחסן) stays the order-level `warehouse`, else
// 1: a blank field 72 means "the document's warehouse", so a line without one
// takes it, exactly as before.
//
// Why field 72 and not line12 on that row: line12 is a header field,
// repeated on every row of one document; Hashavshevet reads it as the
// document's warehouse. Field 72 is the per-move warehouse the official
// layout carries for exactly this, so one document can take its lines from
// several warehouses.
const lineWarehouseLine = 72

// lineWarehouseField is the wire path of the i-th line's warehouse in a 400.
func lineWarehouseField(i int) string { return fmt.Sprintf("details[%d]/warehouse", i) }

// lineWarehouseValue is the text written in field 72: "" (blank, the
// document's warehouse) for 0.
func lineWarehouseValue(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// ValidateLineWarehouses checks every line's warehouse against IMOVEIN field
// 72: a whole number from 1 to 999 999 999, like the order-level warehouse
// (line12). 0 = absent. It returns a *FieldError naming
// "details[i]/warehouse", or nil. The route calls it before anything is
// reserved; the writer calls it again for every other caller.
func ValidateLineWarehouses(lines []OrderLineItem) error {
	line := fmt.Sprintf("line%d", lineWarehouseLine)
	max := maxForWidth(line)
	for i, d := range lines {
		if d.Warehouse == 0 {
			continue
		}
		if d.Warehouse < 1 || int64(d.Warehouse) > max {
			return &FieldError{Field: lineWarehouseField(i), Reason: fmt.Sprintf(
				"must be a whole number from 1 to %d (IMOVEIN field %d holds %d digits)", max, lineWarehouseLine, imoveInFieldLengths[line])}
		}
	}
	return nil
}
