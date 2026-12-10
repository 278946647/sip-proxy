package policyrouting

import (
	"reflect"
	"testing"
)

func TestParseGeoIPText(t *testing.T) {
	in := []byte(`# comment line
1.0.16.0/20
IP-CIDR,1.2.4.0/24,no-resolve
IP-CIDR6,2001:db8::/32,no-resolve
1.2.3.4
invalid-row
`)
	got := ParseGeoIPText(in)
	want := []string{"1.0.16.0/20", "1.2.3.4/32", "1.2.4.0/24"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseGeoIPText = %v, want %v", got, want)
	}
}

func TestMergeCIDRStrings(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{"halves merge", []string{"10.0.0.0/25", "10.0.0.128/25"}, []string{"10.0.0.0/24"}},
		{"adjacent merge", []string{"10.0.0.0/24", "10.0.1.0/24"}, []string{"10.0.0.0/23"}},
		{"containment", []string{"192.168.0.0/16", "192.168.1.0/24"}, []string{"192.168.0.0/16"}},
		{"gap kept", []string{"10.0.0.0/24", "10.0.2.0/24"}, []string{"10.0.0.0/24", "10.0.2.0/24"}},
		{"dedupe", []string{"10.0.0.0/24", "10.0.0.0/24"}, []string{"10.0.0.0/24"}},
	}
	for _, c := range cases {
		if got := mergeCIDRStrings(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestRangeToCIDRs(t *testing.T) {
	if got := rangeToCIDRs(0, 0xFFFFFFFF); !reflect.DeepEqual(got, []string{"0.0.0.0/0"}) {
		t.Fatalf("full range = %v", got)
	}
	if got := rangeToCIDRs(1, 1); !reflect.DeepEqual(got, []string{"0.0.0.1/32"}) {
		t.Fatalf("single = %v", got)
	}
	if got := rangeToCIDRs(1, 2); !reflect.DeepEqual(got, []string{"0.0.0.1/32", "0.0.0.2/32"}) {
		t.Fatalf("pair = %v", got)
	}
}

func TestGeoIPGroupValidation(t *testing.T) {
	groups := []Group{{ID: "geo_jp", Name: "日本", Kind: KindGeoIP, Members: []string{"JP", "jp", "us"}}}
	norm, err := NormalizeAndValidateGroups(groups, nil)
	if err != nil {
		t.Fatalf("geoip group rejected: %v", err)
	}
	if !reflect.DeepEqual(norm[0].Members, []string{"jp", "us"}) {
		t.Fatalf("members = %v, want [jp us]", norm[0].Members)
	}
	if _, err := NormalizeAndValidateGroups([]Group{{ID: "g", Name: "bad", Kind: KindGeoIP, Members: []string{"jpn"}}}, nil); err == nil {
		t.Fatal("3-letter country code should be rejected")
	}

	pol := []Policy{{ID: "p1", Name: "P1", Action: ActionProxy, MatchDstGroupID: "geo_jp", DangerAck: true}}
	if _, err := NormalizeAndValidatePolicies(pol, norm, nil, nil); err != nil {
		t.Fatalf("policy with geoip dst rejected: %v", err)
	}
	if got := setNameFor(norm[0]); got != "usr_dst_geo_jp" {
		t.Fatalf("geoip set name = %q", got)
	}
}

func TestChunkStrings(t *testing.T) {
	in := []string{"a", "b", "c", "d", "e"}
	got := chunkStrings(in, 2)
	if len(got) != 3 || len(got[2]) != 1 || got[1][0] != "c" {
		t.Fatalf("chunkStrings = %v", got)
	}
	if chunkStrings(nil, 2) != nil {
		t.Fatal("nil input should yield nil")
	}
}
