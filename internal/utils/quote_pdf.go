package utils

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/models"
)

// QuotePDFInput is everything the Quote PDF prints (FR-CRM-042). Seller is
// our own letterhead (AppSettings.CompanyProfile); Company/Contact are the
// customer, from the quote's Deal. Salesperson (the Deal's assignee) is
// optional. Now decides whether a Sent quote prints as expired.
type QuotePDFInput struct {
	Quote       models.Quote
	Deal        models.Deal
	Company     models.Company
	Contact     models.Contact
	Salesperson *models.User
	Seller      models.CompanyProfile
	Now         time.Time
}

// QuoteSummaryRow is one row of the Quote PDF's totals block.
type QuoteSummaryRow struct {
	Label  string
	Amount float64
	// Total marks the final, highlighted Grand Total row.
	Total bool
}

// QuoteSummaryRows lays out the totals block from ComputeQuoteTotals' figures
// alone — nothing is recomputed here, so the PDF can never disagree with the
// edit page's live totals or the Deal's receivable:
//
//	Subtotal, Discount (if any), Amount before VAT + VAT (if VAT is on;
//	"included" for incl_tax prices), Total incl. VAT + WHT (if WHT is on —
//	WHT is withheld from what's paid, so it reads as a deduction), then
//	Grand Total (= QuoteTotals.GrandTotal, what BahtText spells out).
func QuoteSummaryRows(q *models.Quote) []QuoteSummaryRow {
	totals := QuoteTotalsOf(q)
	rows := []QuoteSummaryRow{{Label: "รวมเป็นเงิน / Subtotal", Amount: totals.Subtotal}}
	if totals.DiscountTotal != 0 {
		rows = append(rows, QuoteSummaryRow{Label: "ส่วนลด / Discount", Amount: -totals.DiscountTotal})
	}
	if q.VatEnabled {
		vatLabel := "ภาษีมูลค่าเพิ่ม 7% / VAT 7%"
		if q.PriceType == models.QuotePriceTypeInclTax {
			vatLabel = "ภาษีมูลค่าเพิ่ม 7% (รวมในราคา) / VAT 7% (included)"
		}
		rows = append(rows,
			QuoteSummaryRow{Label: "ราคาก่อนภาษี / Amount before VAT", Amount: totals.TaxableAmount},
			QuoteSummaryRow{Label: vatLabel, Amount: totals.Vat},
		)
	}
	if q.WhtEnabled {
		rows = append(rows,
			QuoteSummaryRow{Label: "รวมทั้งสิ้น / Total", Amount: RoundSatang(totals.ReceivableAmount())},
			QuoteSummaryRow{Label: fmt.Sprintf("หัก ณ ที่จ่าย %s%% / Withholding tax %s%%", formatNumber(q.WhtRate, 2), formatNumber(q.WhtRate, 2)), Amount: -totals.Wht},
		)
	}
	return append(rows, QuoteSummaryRow{Label: "จำนวนเงินรวมทั้งสิ้น / Grand Total", Amount: totals.GrandTotal, Total: true})
}

// Page geometry (mm) and palette. The accent is the app's primary navy.
const (
	qpMargin      = 15.0
	qpContentW    = 180.0
	qpBottomSpace = 18.0 // reserved for the footer
)

var (
	qpAccent  = [3]int{31, 38, 56}
	qpMuted   = [3]int{100, 106, 120}
	qpText    = [3]int{33, 37, 41}
	qpBorder  = [3]int{214, 218, 226}
	qpShade   = [3]int{244, 245, 248}
	qpZebra   = [3]int{250, 250, 252}
	qpWarning = [3]int{180, 83, 9}
)

type quoteDoc struct {
	pdf *fpdf.Fpdf
	in  QuotePDFInput
	// style is the current font style, which ThaiText's mark offsets
	// depend on (fpdf has no getter for it).
	style string
}

// RenderQuotePDF draws the customer-facing quotation: letterhead (seller
// details), document number/dates, customer block, scope of work, line
// items, the QuoteSummaryRows totals with the grand total in Thai words,
// notes/terms (never InternalNotes) and signature blocks. Bilingual
// Thai/English labels, Sarabun throughout (NewPDF), A4 portrait.
func RenderQuotePDF(in QuotePDFInput) ([]byte, error) {
	d := &quoteDoc{pdf: NewPDF(), in: in}
	pdf := d.pdf
	pdf.SetMargins(qpMargin, qpMargin, qpMargin)
	pdf.SetAutoPageBreak(false, qpBottomSpace)
	pdf.AliasNbPages("{nb}")
	pdf.SetTitle(d.title(), true)
	if in.Seller.CompanyName != "" {
		pdf.SetAuthor(in.Seller.CompanyName, true)
	}
	pdf.SetCreator("I GEAR GEEK Sales System", true)
	pdf.SetHeaderFunc(d.continuationHeader)
	pdf.SetFooterFunc(d.footer)

	pdf.AddPage()
	d.letterhead()
	d.customerBlock()
	d.scopeOfWork()
	d.itemsTable()
	d.totals()
	d.notes()
	d.signatures()

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (d *quoteDoc) number() string { return DerefString(d.in.Quote.Number) }

func (d *quoteDoc) title() string {
	if n := d.number(); n != "" {
		return "ใบเสนอราคา " + n
	}
	return "ใบเสนอราคา"
}

// ── drawing primitives ──────────────────────────────────────────────

func (d *quoteDoc) font(style string, size float64, color [3]int) {
	d.style = style
	d.pdf.SetFont(PDFFont, style, size)
	d.pdf.SetTextColor(color[0], color[1], color[2])
}

// keepStyle is deferred by the header/footer callbacks: fpdf restores its
// own font after them, and d.style has to follow.
func (d *quoteDoc) keepStyle() func() {
	style := d.style
	return func() { d.style = style }
}

// text prints one line in a w-wide, h-high cell at (x, y), aligned "L",
// "C" or "R" with the cell's inner margin and vertically centred exactly
// as fpdf's CellFormat would — but through ThaiText, so stacked Thai marks
// render.
func (d *quoteDoc) text(x, y, w, h float64, s, align string) {
	if s == "" {
		return
	}
	pad := d.pdf.GetCellMargin()
	left := x + pad
	switch align {
	case "R":
		left = x + w - pad - d.pdf.GetStringWidth(s)
	case "C":
		left = x + (w-d.pdf.GetStringWidth(s))/2
	}
	_, size := d.pdf.GetFontSize()
	ThaiText(d.pdf, left, y+0.5*h+0.3*size, s, d.style)
}

// lines prints wrapped text starting at (x, y), lineH apart, and returns
// the y below it.
func (d *quoteDoc) lines(x, y, w, lineH float64, s, align string) float64 {
	for _, line := range WrapText(d.pdf, s, w) {
		d.text(x, y, w, lineH, line, align)
		y += lineH
	}
	return y
}

func (d *quoteDoc) fill(c [3]int) { d.pdf.SetFillColor(c[0], c[1], c[2]) }
func (d *quoteDoc) draw(c [3]int) { d.pdf.SetDrawColor(c[0], c[1], c[2]) }

func (d *quoteDoc) pageBottom() float64 {
	_, h := d.pdf.GetPageSize()
	return h - qpBottomSpace
}

// ensureSpace starts a new page when h more mm won't fit, returning the y
// to continue from.
func (d *quoteDoc) ensureSpace(y, h float64) float64 {
	if y+h <= d.pageBottom() {
		return y
	}
	d.pdf.AddPage()
	return d.pdf.GetY()
}

// ── page furniture ─────────────────────────────────────────────────

// continuationHeader repeats the document number on pages after the first.
func (d *quoteDoc) continuationHeader() {
	if d.pdf.PageNo() == 1 {
		return
	}
	defer d.keepStyle()()
	d.font("", 9, qpMuted)
	label := d.title()
	if d.in.Seller.CompanyName != "" {
		d.text(qpMargin, 9, qpContentW/2, 5, d.in.Seller.CompanyName, "L")
	}
	d.text(qpMargin+qpContentW/2, 9, qpContentW/2, 5, label+" (ต่อ / continued)", "R")
	d.draw(qpBorder)
	d.pdf.SetLineWidth(0.2)
	d.pdf.Line(qpMargin, 15, qpMargin+qpContentW, 15)
	d.pdf.SetY(19)
}

func (d *quoteDoc) footer() {
	defer d.keepStyle()()
	_, h := d.pdf.GetPageSize()
	y := h - 12
	d.draw(qpBorder)
	d.pdf.SetLineWidth(0.2)
	d.pdf.Line(qpMargin, y-1.5, qpMargin+qpContentW, y-1.5)
	d.font("", 8, qpMuted)
	left := d.title()
	if d.in.Seller.CompanyName != "" {
		left = d.in.Seller.CompanyName + "  ·  " + left
	}
	d.text(qpMargin, y, 140, 5, left, "L")
	// Left-aligned in a right-hand cell: {nb} is swapped for the page count
	// only after layout, so right-aligning would measure the placeholder.
	d.text(qpMargin+qpContentW-22, y, 22, 5, fmt.Sprintf("หน้า %d / {nb}", d.pdf.PageNo()), "L")
}

// ── sections ───────────────────────────────────────────────────────

// letterhead: seller details on the left, the document title, a status
// stamp (anything but Sent) and the number/dates on the right.
func (d *quoteDoc) letterhead() {
	seller, q := d.in.Seller, d.in.Quote
	top := qpMargin
	leftW, rightX, rightW := 108.0, qpMargin+112, 68.0

	y := top
	if seller.CompanyName != "" {
		d.font("B", 15, qpAccent)
		y = d.lines(qpMargin, y, leftW, 7, seller.CompanyName, "L")
	}
	if seller.CompanyNameEn != "" {
		d.font("", 10, qpText)
		y = d.lines(qpMargin, y, leftW, 5, seller.CompanyNameEn, "L")
	}
	y += 1
	d.font("", 9, qpText)
	if seller.CompanyAddress != "" {
		y = d.lines(qpMargin, y, leftW, 4.4, seller.CompanyAddress, "L")
	}
	if line := taxIDLine(seller.CompanyTaxID, seller.CompanyBranchCode); line != "" {
		y = d.lines(qpMargin, y, leftW, 4.4, line, "L")
	}
	var contact []string
	if seller.CompanyPhone != "" {
		contact = append(contact, "โทร / Tel. "+seller.CompanyPhone)
	}
	if seller.CompanyEmail != "" {
		contact = append(contact, seller.CompanyEmail)
	}
	if seller.CompanyWebsite != "" {
		contact = append(contact, seller.CompanyWebsite)
	}
	if len(contact) > 0 {
		y = d.lines(qpMargin, y, leftW, 4.4, strings.Join(contact, "  ·  "), "L")
	}

	// Right: title block.
	ry := top
	d.font("B", 20, qpAccent)
	d.text(rightX, ry, rightW, 9, "ใบเสนอราคา", "R")
	ry += 9
	d.font("", 10, qpMuted)
	d.text(rightX, ry, rightW, 5, "QUOTATION", "R")
	ry += 6
	if stamp := quoteStatusStamp(q.EffectiveStatusAt(d.in.Now)); stamp != "" {
		d.font("B", 9, qpWarning)
		d.text(rightX, ry, rightW, 5, stamp, "R")
		ry += 6
	}
	ry += 1

	meta := [][2]string{{"เลขที่ / No.", orDash(d.number())}}
	if q.RevisionNo > 0 {
		meta = append(meta, [2]string{"ฉบับแก้ไข / Revision", strconv.Itoa(q.RevisionNo)})
	}
	issued := formatDocDate(q.IssueDate)
	if issued == "" && !q.CreatedAt.IsZero() {
		issued = calendar.LocalDay(q.CreatedAt).Format("02/01/2006")
	}
	meta = append(meta, [2]string{"วันที่ / Date", orDash(issued)})
	if valid := formatDocDate(q.ValidityDate); valid != "" {
		meta = append(meta, [2]string{"ยืนราคาถึง / Valid until", valid})
	}
	if q.CreditDays > 0 {
		meta = append(meta, [2]string{"เครดิต / Credit", fmt.Sprintf("%d วัน / days", q.CreditDays)})
	}
	if ref := DerefString(q.ReferenceNumber); ref != "" {
		meta = append(meta, [2]string{"อ้างอิง / Reference", ref})
	}
	metaH := float64(len(meta))*5.2 + 3
	d.fill(qpShade)
	d.pdf.Rect(rightX, ry, rightW, metaH, "F")
	ry += 1.5
	for _, row := range meta {
		d.font("", 8.5, qpMuted)
		d.text(rightX+2.5, ry, 30, 5.2, row[0], "L")
		d.font("B", 9, qpText)
		d.text(rightX+32, ry, rightW-34.5, 5.2, row[1], "R")
		ry += 5.2
	}
	ry += 1.5

	y = math.Max(y, ry) + 4
	d.fill(qpAccent)
	d.pdf.Rect(qpMargin, y, qpContentW, 0.8, "F")
	d.pdf.SetY(y + 5)
}

// customerBlock: who it's for (left) and the project / our salesperson
// (right), as two shaded panels of equal height.
func (d *quoteDoc) customerBlock() {
	company, contact, deal := d.in.Company, d.in.Contact, d.in.Deal
	y := d.pdf.GetY()
	gap := 4.0
	leftW := 108.0
	rightX, rightW := qpMargin+leftW+gap, qpContentW-leftW-gap
	pad := 3.0

	type line struct {
		text  string
		style string
		size  float64
		color [3]int
		h     float64
	}
	var left []line
	left = append(left, line{"ลูกค้า / Customer", "", 8, qpMuted, 4.5})
	if name := StringOrDefault(company.LegalName, company.Name); name != "" {
		left = append(left, line{name, "B", 11, qpText, 5.5})
	}
	if address := strings.TrimSpace(DerefString(company.Address) + " " + DerefString(company.PostalCode)); address != "" {
		left = append(left, line{address, "", 9, qpText, 4.4})
	}
	if tax := taxIDLine(DerefString(company.TaxID), DerefString(company.BranchCode)); tax != "" {
		left = append(left, line{tax, "", 9, qpText, 4.4})
	}
	if contact.Name != "" {
		attn := "ผู้ติดต่อ / Attn: " + contact.Name
		if contact.RoleTitle != "" {
			attn += " (" + contact.RoleTitle + ")"
		}
		left = append(left, line{attn, "", 9, qpText, 4.4})
	}
	if reach := joinNonEmpty("  ·  ", contact.Phone, contact.Email); reach != "" {
		left = append(left, line{reach, "", 9, qpText, 4.4})
	}

	var right []line
	if deal.Title != "" {
		right = append(right, line{"โครงการ / Project", "", 8, qpMuted, 4.5}, line{deal.Title, "B", 9.5, qpText, 4.8})
	}
	if sp := d.in.Salesperson; sp != nil {
		right = append(right, line{"ผู้เสนอราคา / Sales contact", "", 8, qpMuted, 4.5},
			line{strings.TrimSpace(sp.FirstName + " " + sp.LastName), "", 9, qpText, 4.4})
		if reach := joinNonEmpty("  ·  ", sp.Tel, sp.Email); reach != "" {
			right = append(right, line{reach, "", 8.5, qpText, 4.2})
		}
	}
	priceType := "ราคาไม่รวมภาษีมูลค่าเพิ่ม / Prices exclude VAT"
	if d.in.Quote.PriceType == models.QuotePriceTypeInclTax {
		priceType = "ราคารวมภาษีมูลค่าเพิ่มแล้ว / Prices include VAT"
	}
	if !d.in.Quote.VatEnabled {
		priceType = "ไม่มีภาษีมูลค่าเพิ่ม / No VAT"
	}
	right = append(right, line{"เงื่อนไขราคา / Pricing", "", 8, qpMuted, 4.5}, line{priceType, "", 9, qpText, 4.4})

	// Measure, then draw.
	measure := func(ls []line, w float64) (h float64, wrapped [][]string) {
		for _, l := range ls {
			d.font(l.style, l.size, l.color)
			wl := WrapText(d.pdf, l.text, w)
			wrapped = append(wrapped, wl)
			h += float64(len(wl)) * l.h
		}
		return h, wrapped
	}
	lh, lw := measure(left, leftW-2*pad)
	rh, rw := measure(right, rightW-2*pad)
	boxH := math.Max(lh, rh) + 2*pad
	y = d.ensureSpace(y, boxH)

	d.fill(qpShade)
	d.pdf.Rect(qpMargin, y, leftW, boxH, "F")
	d.pdf.Rect(rightX, y, rightW, boxH, "F")
	render := func(ls []line, wrapped [][]string, x, w float64) {
		ly := y + pad
		for i, l := range ls {
			d.font(l.style, l.size, l.color)
			for _, text := range wrapped[i] {
				d.text(x+pad, ly, w-2*pad, l.h, text, "L")
				ly += l.h
			}
		}
	}
	render(left, lw, qpMargin, leftW)
	render(right, rw, rightX, rightW)
	d.pdf.SetY(y + boxH + 6)
}

func (d *quoteDoc) scopeOfWork() {
	scope := strings.TrimSpace(d.in.Quote.ScopeOfWork)
	if scope == "" {
		return
	}
	y := d.sectionHeading(d.pdf.GetY(), "ขอบเขตงาน / Scope of Work", 12)
	d.font("", 9.5, qpText)
	for _, line := range WrapText(d.pdf, scope, qpContentW) {
		y = d.ensureSpace(y, 4.8)
		d.font("", 9.5, qpText)
		d.text(qpMargin, y, qpContentW, 4.8, line, "L")
		y += 4.8
	}
	d.pdf.SetY(y + 5)
}

// sectionHeading prints a small accent heading, keeping at least minBody mm
// of content on the same page, and returns the y below it.
func (d *quoteDoc) sectionHeading(y float64, title string, minBody float64) float64 {
	y = d.ensureSpace(y, 7+minBody)
	d.font("B", 10, qpAccent)
	d.text(qpMargin, y, qpContentW, 6, title, "L")
	return y + 7
}

type itemColumn struct {
	th, en string
	w      float64
	align  string
}

func (d *quoteDoc) itemColumns() []itemColumn {
	showDiscount := false
	for _, item := range d.in.Quote.Items {
		if item.DiscountPercent != 0 {
			showDiscount = true
		}
	}
	cols := []itemColumn{
		{"ลำดับ", "No.", 11, "C"},
		{"รายการ", "Description", 0, "L"},
		{"จำนวน", "Qty", 17, "R"},
		{"ราคาต่อหน่วย", "Unit Price", 27, "R"},
	}
	if showDiscount {
		cols = append(cols, itemColumn{"ส่วนลด", "Disc. %", 16, "R"})
	}
	cols = append(cols, itemColumn{"จำนวนเงิน", "Amount", 29, "R"})
	used := 0.0
	for _, c := range cols {
		used += c.w
	}
	cols[1].w = qpContentW - used
	return cols
}

func (d *quoteDoc) itemsHeader(cols []itemColumn, y float64) float64 {
	const h = 10.5
	d.fill(qpAccent)
	d.pdf.Rect(qpMargin, y, qpContentW, h, "F")
	x := qpMargin
	for _, c := range cols {
		d.font("B", 8.5, [3]int{255, 255, 255})
		d.text(x+1.5, y+1, c.w-3, 4.5, c.th, c.align)
		d.font("", 7.5, [3]int{215, 220, 235})
		d.text(x+1.5, y+5.2, c.w-3, 4, c.en, c.align)
		x += c.w
	}
	return y + h
}

// itemsTable draws one row per item, sized to its wrapped description, and
// starts a new page (repeating the header) instead of splitting a row.
func (d *quoteDoc) itemsTable() {
	cols := d.itemColumns()
	y := d.ensureSpace(d.pdf.GetY(), 10.5+9)
	y = d.itemsHeader(cols, y)

	const lineH, padY = 4.6, 2.2
	items := d.in.Quote.Items
	if len(items) == 0 {
		d.font("", 9, qpMuted)
		d.text(qpMargin, y+2, qpContentW, 6, "ไม่มีรายการสินค้า/บริการ / No line items", "C")
		y += 10
	}
	for i, item := range items {
		d.font("", 9, qpText)
		desc := WrapText(d.pdf, strings.TrimSpace(item.Description), cols[1].w-3)
		rowH := float64(len(desc))*lineH + 2*padY
		if y+rowH > d.pageBottom() {
			d.pdf.AddPage()
			y = d.itemsHeader(cols, d.pdf.GetY())
		}
		if i%2 == 1 {
			d.fill(qpZebra)
			d.pdf.Rect(qpMargin, y, qpContentW, rowH, "F")
		}
		values := []string{strconv.Itoa(i + 1), "", formatNumber(item.Qty, 2), formatMoney(item.Price)}
		if len(cols) == 6 {
			values = append(values, formatNumber(item.DiscountPercent, 2)+"%")
		}
		values = append(values, formatMoney(QuoteLineTotal(item)))

		x := qpMargin
		d.font("", 9, qpText)
		for ci, c := range cols {
			if ci == 1 {
				ly := y + padY
				for _, line := range desc {
					d.text(x+1.5, ly, c.w-3, lineH, line, "L")
					ly += lineH
				}
			} else {
				d.text(x+1.5, y+padY, c.w-3, lineH, values[ci], c.align)
			}
			x += c.w
		}
		y += rowH
		d.draw(qpBorder)
		d.pdf.SetLineWidth(0.2)
		d.pdf.Line(qpMargin, y, qpMargin+qpContentW, y)
	}
	d.pdf.SetY(y + 4)
}

// totals: the amount in Thai words on the left, QuoteSummaryRows on the
// right.
func (d *quoteDoc) totals() {
	rows := QuoteSummaryRows(&d.in.Quote)
	const rowH, totalH = 6.0, 8.5
	blockH := float64(len(rows)-1)*rowH + totalH
	y := d.ensureSpace(d.pdf.GetY(), blockH)

	rightX, rightW := qpMargin+96, qpContentW-96
	ry := y
	for _, r := range rows {
		h := rowH
		if r.Total {
			h = totalH
			d.fill(qpAccent)
			d.pdf.Rect(rightX, ry, rightW, h, "F")
			d.font("B", 10, [3]int{255, 255, 255})
		} else {
			d.font("", 9, qpText)
		}
		// Long bilingual labels (e.g. VAT included in prices) shrink to fit
		// rather than run into the amount.
		for size, _ := d.pdf.GetFontSize(); size > 7 && d.pdf.GetStringWidth(r.Label) > rightW-36; size -= 0.5 {
			d.pdf.SetFontSize(size - 0.5)
		}
		d.text(rightX+2, ry, rightW-34, h, r.Label, "L")
		if r.Total {
			d.font("B", 11, [3]int{255, 255, 255})
		} else {
			d.font("", 9.5, qpText)
		}
		d.text(rightX+rightW-34, ry, 32, h, formatMoney(r.Amount), "R")
		ry += h
	}

	// Amount in words, level with the grand total row.
	wordsW := 92.0
	d.font("", 8, qpMuted)
	wy := ry - totalH - 5
	d.text(qpMargin, wy, wordsW, 5, "จำนวนเงิน (ตัวอักษร) / Amount in words", "L")
	d.fill(qpShade)
	d.pdf.Rect(qpMargin, ry-totalH, wordsW, totalH, "F")
	d.font("B", 9.5, qpText)
	words := WrapText(d.pdf, "("+BahtText(rows[len(rows)-1].Amount)+")", wordsW-4)
	if len(words) > 1 {
		d.font("B", 8, qpText)
		words = WrapText(d.pdf, "("+BahtText(rows[len(rows)-1].Amount)+")", wordsW-4)
	}
	lineH := totalH / float64(len(words))
	for i, w := range words {
		d.text(qpMargin+2, ry-totalH+float64(i)*lineH, wordsW-4, lineH, w, "C")
	}
	d.pdf.SetY(ry + 7)
}

// notes prints the quote's own Notes, then the company's standard terms.
// InternalNotes never reaches the PDF.
func (d *quoteDoc) notes() {
	sections := [][2]string{
		{"หมายเหตุ / Notes", strings.TrimSpace(DerefString(d.in.Quote.Notes))},
		{"เงื่อนไข / Terms & Conditions", strings.TrimSpace(d.in.Seller.QuoteTerms)},
	}
	for _, s := range sections {
		if s[1] == "" {
			continue
		}
		y := d.sectionHeading(d.pdf.GetY(), s[0], 9)
		d.font("", 9, qpText)
		for _, line := range WrapText(d.pdf, s[1], qpContentW) {
			y = d.ensureSpace(y, 4.6)
			d.font("", 9, qpText)
			d.text(qpMargin, y, qpContentW, 4.6, line, "L")
			y += 4.6
		}
		d.pdf.SetY(y + 4)
	}
}

// signatures: "quoted by" (us) and "accepted by" (the customer), anchored
// to the bottom of the last page when there's room.
func (d *quoteDoc) signatures() {
	const blockH = 40.0
	y := d.pdf.GetY() + 4
	if y+blockH > d.pageBottom() {
		d.pdf.AddPage()
		y = d.pdf.GetY()
	}
	y = math.Max(y, d.pageBottom()-blockH)

	salesName := ""
	if sp := d.in.Salesperson; sp != nil {
		salesName = strings.TrimSpace(sp.FirstName + " " + sp.LastName)
	}
	blocks := []struct {
		heading, party, name string
	}{
		{"ผู้เสนอราคา / Quoted by", d.in.Seller.CompanyName, salesName},
		{"ผู้อนุมัติสั่งซื้อ / Accepted by", StringOrDefault(d.in.Company.LegalName, d.in.Company.Name), ""},
	}
	w, gap := 84.0, 12.0
	for i, b := range blocks {
		x := qpMargin + float64(i)*(w+gap)
		d.draw(qpBorder)
		d.pdf.SetLineWidth(0.25)
		d.pdf.Rect(x, y, w, blockH, "D")
		d.font("B", 9, qpAccent)
		d.text(x+3, y+2, w-6, 5, b.heading, "L")
		if b.party != "" {
			d.font("", 8, qpMuted)
			d.text(x+3, y+7, w-6, 4.5, truncateToWidth(d.pdf, b.party, w-6), "L")
		}
		lineY := y + 24
		d.draw(qpMuted)
		d.pdf.SetDashPattern([]float64{0.8, 0.8}, 0)
		d.pdf.Line(x+10, lineY, x+w-10, lineY)
		d.pdf.SetDashPattern([]float64{}, 0)
		d.font("", 8.5, qpText)
		name := "(                                        )"
		if b.name != "" {
			name = "( " + b.name + " )"
		}
		d.text(x+3, lineY+1.5, w-6, 5, name, "C")
		d.font("", 8, qpMuted)
		d.text(x+3, lineY+7.5, w-6, 5, "วันที่ / Date  ______ / ______ / ________", "C")
	}
}

// ── formatting helpers ─────────────────────────────────────────────

// formatMoney prints 2 decimals with thousands separators: 1234.5 →
// "1,234.50", -50 → "-50.00".
func formatMoney(v float64) string {
	v = RoundSatang(v)
	neg := v < 0
	s := strconv.FormatFloat(math.Abs(v), 'f', 2, 64)
	intPart, frac := s[:len(s)-3], s[len(s)-3:]
	var b strings.Builder
	for i, r := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	out := b.String() + frac
	if neg && out != "0.00" {
		out = "-" + out
	}
	return out
}

// formatNumber prints up to maxDecimals decimals without trailing zeros:
// 2 → "2", 2.5 → "2.5", 1234 → "1,234".
func formatNumber(v float64, maxDecimals int) string {
	s := strconv.FormatFloat(v, 'f', maxDecimals, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	intPart, frac := s, ""
	if dot := strings.IndexByte(s, '.'); dot >= 0 {
		intPart, frac = s[:dot], s[dot:]
	}
	neg := strings.HasPrefix(intPart, "-")
	intPart = strings.TrimPrefix(intPart, "-")
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	for i, r := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String() + frac
}

// formatDocDate prints a date-only (or RFC3339) field as DD/MM/YYYY in
// the server's local calendar; "" when unset or unparseable.
func formatDocDate(v *string) string {
	if v == nil || *v == "" {
		return ""
	}
	day, ok := calendar.ParseLocalDay(*v)
	if !ok {
		return ""
	}
	return day.Format("02/01/2006")
}

// taxIDLine is "เลขประจำตัวผู้เสียภาษี / Tax ID 0105… (สำนักงานใหญ่)", or
// just the branch when there's no tax ID; "" when neither is set.
func taxIDLine(taxID, branchCode string) string {
	branch := branchLabel(branchCode)
	switch {
	case taxID != "" && branch != "":
		return fmt.Sprintf("เลขประจำตัวผู้เสียภาษี / Tax ID %s (%s)", taxID, branch)
	case taxID != "":
		return "เลขประจำตัวผู้เสียภาษี / Tax ID " + taxID
	case branch != "":
		return "สาขา / Branch: " + branch
	}
	return ""
}

// quoteStatusStamp is the label printed under the title for a quote that
// isn't simply out with the customer (Sent prints none).
func quoteStatusStamp(s models.QuoteStatus) string {
	switch s {
	case models.QuoteStatusDraft:
		return "ฉบับร่าง / DRAFT"
	case models.QuoteStatusAccepted:
		return "อนุมัติแล้ว / ACCEPTED"
	case models.QuoteStatusRejected:
		return "ไม่อนุมัติ / REJECTED"
	case models.QuoteStatusExpired:
		return "หมดอายุ / EXPIRED"
	}
	return ""
}

func truncateToWidth(pdf *fpdf.Fpdf, s string, w float64) string {
	if pdf.GetStringWidth(s) <= w {
		return s
	}
	clusters := textClusters(s)
	for len(clusters) > 0 && pdf.GetStringWidth(strings.Join(clusters, "")+"…") > w {
		clusters = clusters[:len(clusters)-1]
	}
	return strings.Join(clusters, "") + "…"
}

func joinNonEmpty(sep string, parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, sep)
}

func orDash(s string) string { return orDefault(s, "-") }
