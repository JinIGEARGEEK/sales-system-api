package registry

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var checkedAt = time.Date(2026, 12, 3, 2, 0, 0, 0, time.UTC)

// testdata/dbd_ptt.json is DBD's real response for PTT (0107544000108),
// captured 2026-12-03 — public registry data of a listed company.
func TestParseDBD_RealResponse(t *testing.T) {
	body, err := os.ReadFile("testdata/dbd_ptt.json")
	require.NoError(t, err)

	snap, err := ParseDBD(body, checkedAt)
	require.NoError(t, err)
	assert.Equal(t, "dbd", snap.Source)
	assert.Equal(t, "0107544000108", snap.JuristicID)
	assert.Equal(t, "บริษัท ปตท. จำกัด (มหาชน)", snap.NameTH)
	assert.Equal(t, "PTT PUBLIC COMPANY LIMITED", snap.NameEN)
	assert.Equal(t, "บริษัทมหาชนจำกัด", snap.JuristicType)
	assert.Equal(t, "ยังดำเนินกิจการอยู่", snap.Status)
	assert.True(t, snap.Operating)
	require.NotNil(t, snap.RegisteredOn)
	assert.Equal(t, "2001-10-01", *snap.RegisteredOn)
	require.NotNil(t, snap.RegisteredCapital)
	assert.Equal(t, 28324335850.0, *snap.RegisteredCapital)
	require.NotNil(t, snap.PaidUpCapital)
	assert.Equal(t, 28324335850.0, *snap.PaidUpCapital)
	assert.True(t, snap.HeadOffice)
	assert.Equal(t, "71209", snap.ObjectiveCode)
	assert.NotEmpty(t, snap.ObjectiveTH)
	assert.NotEmpty(t, snap.ObjectiveEN)
	// The road is already in DBD's own address line, so it isn't repeated.
	assert.Equal(t, "555 ถนนวิภาวดีรังสิต แขวงจตุจักร เขตจตุจักร กรุงเทพมหานคร", snap.Address)
	assert.Equal(t, "จตุจักร", snap.SubDistrict)
	assert.Equal(t, "เขตจตุจักร", snap.District)
	assert.Equal(t, "กรุงเทพมหานคร", snap.Province)
	assert.Equal(t, checkedAt, snap.CheckedAt)
}

func TestParseDBD_NotFound(t *testing.T) {
	body, err := os.ReadFile("testdata/dbd_not_found.json")
	require.NoError(t, err)
	_, err = ParseDBD(body, checkedAt)
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestParseDBD_UnreadableIsUnavailable(t *testing.T) {
	for name, body := range map[string]string{
		"not json":       "<html>maintenance</html>",
		"unknown status": `{"status":{"code":"9999","description":"error"},"data":[]}`,
		"no name":        `{"status":{"code":"1000"},"data":[{"cd:OrganizationJuristicPerson":{"cd:OrganizationJuristicID":"0107544000108"}}]}`,
	} {
		_, err := ParseDBD([]byte(body), checkedAt)
		assert.ErrorIs(t, err, ErrUnavailable, name)
	}
}

// A provincial address gets ตำบล/อำเภอ/จังหวัด labels and the parts DBD's
// own line leaves out; objective and address may come as lists; a closed
// company isn't Operating and a branch isn't the head office.
func TestParseDBD_ProvincialBranchAndLists(t *testing.T) {
	body := `{"status":{"code":"1000","description":"Success"},"data":[{"cd:OrganizationJuristicPerson":{
		"cd:OrganizationJuristicID":"0505555000111","cd:OrganizationJuristicNameTH":"บริษัท ตัวอย่าง  จำกัด",
		"cd:OrganizationJuristicNameEN":"","cd:OrganizationJuristicType":"บริษัทจำกัด",
		"cd:OrganizationJuristicRegisterDate":"","cd:OrganizationJuristicStatus":"เลิก",
		"cd:OrganizationJuristicRegisterCapital":"","cd:OrganizationJuristicPaidUpCapital":null,
		"cd:OrganizationJuristicBranchName":"สาขาที่ 1",
		"cd:OrganizationJuristicObjective":[{"td:JuristicObjectiveCode":"62011","td:JuristicObjectiveTextTH":"การพัฒนาซอฟต์แวร์"}],
		"cd:OrganizationJuristicAddress":{"cr:AddressType":[{"cd:Address":"123/45","cd:Building":"ไอทีทาวเวอร์","cd:Floor":"5","cd:Moo":"3","cd:Soi":"สุขเกษม","cd:Road":"นิมมานเหมินท์",
			"cd:CitySubDivision":{"cr:CitySubDivisionTextTH":"สุเทพ"},"cd:City":{"cr:CityTextTH":"เมืองเชียงใหม่"},"cd:CountrySubDivision":{"cr:CountrySubDivisionTextTH":"เชียงใหม่"}}]}}}]}`
	snap, err := ParseDBD([]byte(body), checkedAt)
	require.NoError(t, err)
	assert.Equal(t, "บริษัท ตัวอย่าง จำกัด", snap.NameTH, "whitespace collapsed")
	assert.False(t, snap.Operating)
	assert.False(t, snap.HeadOffice)
	assert.Nil(t, snap.RegisteredOn)
	assert.Nil(t, snap.RegisteredCapital)
	assert.Nil(t, snap.PaidUpCapital)
	assert.Equal(t, "62011", snap.ObjectiveCode)
	assert.Equal(t, "123/45 อาคารไอทีทาวเวอร์ ชั้น 5 หมู่ 3 ซอยสุขเกษม ถนนนิมมานเหมินท์ ตำบลสุเทพ อำเภอเมืองเชียงใหม่ จังหวัดเชียงใหม่", snap.Address)
}

func TestDBD_Lookup(t *testing.T) {
	ptt, err := os.ReadFile("testdata/dbd_ptt.json")
	require.NoError(t, err)
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		switch r.URL.Path {
		case "/api/v1/juristic_person/0107544000108":
			w.Header().Set("Content-Type", "text/html; charset=utf-8") // as DBD does
			_, _ = w.Write(ptt)
		case "/api/v1/juristic_person/0105559999996":
			_, _ = w.Write([]byte(`{"status":{"code":"1004","description":"No data available"},"data":[]}`))
		default:
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer srv.Close()
	d := NewDBD(srv.URL + "/api/v1/juristic_person/")
	d.Now = func() time.Time { return checkedAt }

	snap, err := d.Lookup(context.Background(), "0107544000108")
	require.NoError(t, err)
	assert.Equal(t, "/api/v1/juristic_person/0107544000108", gotPath)
	assert.Equal(t, "PTT PUBLIC COMPANY LIMITED", snap.NameEN)

	_, err = d.Lookup(context.Background(), "0105559999996")
	assert.ErrorIs(t, err, ErrNotFound)

	_, err = d.Lookup(context.Background(), "0000000000000")
	assert.ErrorIs(t, err, ErrUnavailable)

	srv.Close()
	_, err = d.Lookup(context.Background(), "0107544000108")
	assert.True(t, errors.Is(err, ErrUnavailable), "a dead upstream is unavailable, not not-found")
}
