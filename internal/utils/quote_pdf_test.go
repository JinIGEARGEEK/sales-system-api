package utils

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/igeargeek/sales-system-api/internal/models"
)

func strPtr(s string) *string { return &s }

// sampleQuotePDFInput is a deliberately busy quote: Thai everywhere, a long
// unspaced Thai description, discounts, VAT + WHT, notes and terms, and
// enough items to run onto a second page.
func sampleQuotePDFInput() QuotePDFInput {
	items := []models.QuoteItem{
		{Description: "ค่าพัฒนาระบบ CRM — Phase 1 (วิเคราะห์ระบบ ออกแบบ UX/UI และพัฒนาโมดูลลูกค้าเป้าหมาย ดีล ใบเสนอราคา)", Qty: 1, Price: 350000},
		{Description: "ค่าบริการดูแลระบบรายเดือนพร้อมสำรองข้อมูลอัตโนมัติและรายงานสรุปประจำเดือนส่งให้ผู้บริหารทางอีเมล", Qty: 12, Price: 15000, DiscountPercent: 10},
		{Description: "Cloud hosting (AWS ap-southeast-1)\nรวมค่า SSL และโดเมน", Qty: 12, Price: 4500},
		{Description: "อบรมการใช้งานระบบ", Qty: 2.5, Price: 8000, DiscountPercent: 5},
	}
	for i := 0; i < 14; i++ {
		items = append(items, models.QuoteItem{Description: "รายการเพิ่มเติม — ปรับแต่งรายงานตามความต้องการของฝ่ายขาย", Qty: 1, Price: 2500})
	}
	return QuotePDFInput{
		Quote: models.Quote{
			HardDeleteModel: models.HardDeleteModel{ID: 42},
			Number:          strPtr("QT2026120004"),
			IssueDate:       strPtr("2026-12-02"),
			ValidityDate:    strPtr("2027-01-01"),
			CreditDays:      30,
			ReferenceNumber: strPtr("PO-6612-001"),
			Status:          models.QuoteStatusSent,
			PriceType:       models.QuotePriceTypeExclTax,
			VatEnabled:      true,
			WhtEnabled:      true,
			WhtRate:         3,
			DiscountTotal:   5000,
			ScopeOfWork:     "ออกแบบและพัฒนาระบบบริหารงานขาย (CRM) สำหรับทีมขาย 25 คน ครอบคลุมการจัดการลูกค้าเป้าหมาย ดีล ใบเสนอราคา สัญญา และการชำระเงิน พร้อมรายงานสำหรับผู้บริหาร",
			Notes:           strPtr("ชำระเงินงวดที่ 1 จำนวน 50% เมื่อลงนามสัญญา งวดที่ 2 จำนวน 50% เมื่อส่งมอบงาน"),
			InternalNotes:   strPtr("INTERNAL ONLY — margin 40%"),
			Items:           items,
		},
		Deal: models.Deal{Title: "ระบบ CRM สำหรับฝ่ายขาย"},
		Company: models.Company{
			Name: "ตัวอย่าง", LegalName: strPtr("บริษัท ลูกค้าตัวอย่าง จำกัด (มหาชน)"),
			Address:    strPtr("เลขที่ 999/99 อาคารสำนักงานตัวอย่างทาวเวอร์ ชั้น 25 ถนนพระรามที่ 4 แขวงคลองเตย เขตคลองเตย กรุงเทพมหานคร"),
			PostalCode: strPtr("10110"), TaxID: strPtr("0107555000123"), BranchCode: strPtr("00001"),
		},
		Contact:     models.Contact{Name: "คุณสมหญิง ใจดี", RoleTitle: "ผู้จัดการฝ่ายจัดซื้อ", Phone: "081-234-5678", Email: "somying@example.co.th"},
		Salesperson: &models.User{FirstName: "สมชาย", LastName: "ขายเก่ง", Tel: "089-999-0000", Email: "somchai@example.com"},
		Seller: models.CompanyProfile{
			CompanyName:       "บริษัท ไอ เกียร์ กีค จำกัด",
			CompanyNameEn:     "I GEAR GEEK Co., Ltd.",
			CompanyAddress:    "123/45 ถนนนิมมานเหมินท์ ตำบลสุเทพ อำเภอเมืองเชียงใหม่ จังหวัดเชียงใหม่ 50200",
			CompanyTaxID:      "0505555000111",
			CompanyBranchCode: "00000",
			CompanyPhone:      "053-000-000",
			CompanyEmail:      "sales@example.com",
			CompanyWebsite:    "www.example.com",
			QuoteTerms:        "1. ราคานี้ยืนราคาตามวันที่ระบุ\n2. ระยะเวลาดำเนินงานเริ่มนับจากวันที่ได้รับใบสั่งซื้อ\n3. ค่าน้ำมันและค่าเดินทางไปปฏิบัติงานนอกพื้นที่ ฝั่งธนบุรี ปี 2570 คิดตามจริง",
		},
		Now: time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local),
	}
}

var pdfPageObject = regexp.MustCompile(`/Type /Page\b[^s]`)

// TestRenderQuotePDF renders the busy sample and the emptiest possible
// quote. Set QUOTE_PDF_SAMPLE=/path/out.pdf to keep the sample for a look.
func TestRenderQuotePDF(t *testing.T) {
	out, err := RenderQuotePDF(sampleQuotePDFInput())
	if err != nil {
		t.Fatalf("RenderQuotePDF: %v", err)
	}
	if !bytes.HasPrefix(out, []byte("%PDF-")) {
		t.Fatal("output is not a PDF")
	}
	if !bytes.Contains(bytes.ToLower(out), []byte("sarabun")) {
		t.Error("output PDF does not embed the Sarabun font")
	}
	if pages := len(pdfPageObject.FindAll(out, -1)); pages < 2 {
		t.Errorf("busy sample rendered %d page(s), want it to flow onto a second page", pages)
	}
	if path := os.Getenv("QUOTE_PDF_SAMPLE"); path != "" {
		if err := os.WriteFile(path, out, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := RenderQuotePDF(QuotePDFInput{}); err != nil {
		t.Fatalf("empty quote failed to render: %v", err)
	}
}

// The totals block only ever prints ComputeQuoteTotals' own figures.
func TestQuoteSummaryRows_MatchComputeQuoteTotals(t *testing.T) {
	items := []models.QuoteItem{{Qty: 3, Price: 1999.99, DiscountPercent: 7.5}, {Qty: 1, Price: 10000}}
	cases := []struct {
		name   string
		q      models.Quote
		labels []string
	}{
		{"excl VAT", models.Quote{Items: items, PriceType: models.QuotePriceTypeExclTax, VatEnabled: true},
			[]string{"Subtotal", "Amount before VAT", "VAT 7%", "Grand Total"}},
		{"incl VAT + discount", models.Quote{Items: items, PriceType: models.QuotePriceTypeInclTax, VatEnabled: true, DiscountTotal: 500},
			[]string{"Subtotal", "Discount", "Amount before VAT", "VAT 7% (included)", "Grand Total"}},
		{"VAT + WHT", models.Quote{Items: items, PriceType: models.QuotePriceTypeExclTax, VatEnabled: true, WhtEnabled: true, WhtRate: 3},
			[]string{"Subtotal", "Amount before VAT", "VAT 7%", "Total", "Withholding tax 3%", "Grand Total"}},
		{"no VAT", models.Quote{Items: items, DiscountTotal: 100},
			[]string{"Subtotal", "Discount", "Grand Total"}},
	}
	for _, tc := range cases {
		totals := QuoteTotalsOf(&tc.q)
		rows := QuoteSummaryRows(&tc.q)
		if len(rows) != len(tc.labels) {
			t.Fatalf("%s: %d rows, want %d", tc.name, len(rows), len(tc.labels))
		}
		byLabel := map[string]float64{}
		for i, r := range rows {
			if !strings.HasSuffix(r.Label, "/ "+tc.labels[i]) {
				t.Errorf("%s: row %d = %q, want … / %s", tc.name, i, r.Label, tc.labels[i])
			}
			byLabel[tc.labels[i]] = r.Amount
			if r.Total != (i == len(rows)-1) {
				t.Errorf("%s: only the last row should be the highlighted total", tc.name)
			}
		}
		want := map[string]float64{
			"Subtotal": totals.Subtotal, "Discount": -totals.DiscountTotal,
			"Amount before VAT": totals.TaxableAmount, "VAT 7%": totals.Vat, "VAT 7% (included)": totals.Vat,
			"Total": RoundSatang(totals.TaxableAmount + totals.Vat), "Withholding tax 3%": -totals.Wht,
			"Grand Total": totals.GrandTotal,
		}
		for label, got := range byLabel {
			if got != want[label] {
				t.Errorf("%s: %s = %v, want %v", tc.name, label, got, want[label])
			}
		}
	}
}

func TestWrapText_KeepsThaiClustersTogether(t *testing.T) {
	pdf := NewPDF()
	pdf.AddPage()
	pdf.SetFont(PDFFont, "", 10)
	text := "ค่าบริการดูแลระบบรายเดือนพร้อมสำรองข้อมูลอัตโนมัติและรายงานสรุปประจำเดือนส่งให้ผู้บริหาร\nบรรทัดที่สอง"
	lines := WrapText(pdf, text, 40)
	if len(lines) < 4 {
		t.Fatalf("got %d lines, want the long run wrapped (>= 4): %q", len(lines), lines)
	}
	if lines[len(lines)-1] != "บรรทัดที่สอง" {
		t.Errorf("explicit newline not kept: last line %q", lines[len(lines)-1])
	}
	if strings.Join(lines, "") != strings.ReplaceAll(text, "\n", "") {
		t.Error("wrapping lost or changed characters")
	}
	for _, line := range lines {
		if w := pdf.GetStringWidth(line); w > 40.01 {
			t.Errorf("line %q is %.2fmm wide, over 40", line, w)
		}
		first := []rune(line)[0]
		if thaiAttachesToPrevious(first) {
			t.Errorf("line starts with a mark that belongs to the previous character: %q", line)
		}
		last := []rune(line)[len([]rune(line))-1]
		if last >= 0x0E40 && last <= 0x0E44 {
			t.Errorf("line ends with a leading vowel split from its consonant: %q", line)
		}
	}

	spaced := WrapText(pdf, "alpha beta gamma delta epsilon zeta eta theta", 30)
	for _, line := range spaced {
		if strings.HasPrefix(line, " ") || strings.HasSuffix(line, " ") {
			t.Errorf("space-broken line keeps its space: %q", line)
		}
	}
}

func TestFormatMoneyAndNumber(t *testing.T) {
	money := map[float64]string{0: "0.00", 1234.5: "1,234.50", 1000000: "1,000,000.00", -5000: "-5,000.00", 999.999: "1,000.00", 12.3: "12.30"}
	for v, want := range money {
		if got := formatMoney(v); got != want {
			t.Errorf("formatMoney(%v) = %q, want %q", v, got, want)
		}
	}
	numbers := map[float64]string{2: "2", 2.5: "2.5", 1234: "1,234", 0.126: "0.13", 3: "3"}
	for v, want := range numbers {
		if got := formatNumber(v, 2); got != want {
			t.Errorf("formatNumber(%v) = %q, want %q", v, got, want)
		}
	}
}
