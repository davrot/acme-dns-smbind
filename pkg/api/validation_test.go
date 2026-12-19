package api

import (
	"testing"
)

func TestGetValidSubdomain(t *testing.T) {
	for i, test := range []struct {
		subdomain string
		output    bool
	}{
		{"a097455b-52cc-4569-90c8-7a4b97c6eba8", true},
		{"a-97455b-52cc-4569-90c8-7a4b97c6eba8", true},
		{"foo.example.com", false},
		{"foo-example-com", true},
		{"", false},
		{"&!#!25123!%!'%", false},
	} {
		ret := validSubdomain(test.subdomain)
		if ret != test.output {
			t.Errorf("Test %d: Expected return value %t, but got %t", i, test.output, ret)
		}
	}
}

func TestValidTXT(t *testing.T) {
	for i, test := range []struct {
		txt    string
		output bool
	}{
		{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", true},
		{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", false},
		{"aaaaaaaaaaaaaaaaaaaaaaaaaaaa#aaaaaaaaaaaaaa", false},
		{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", false},
		{"", false},
	} {
		ret := validTXT(test.txt)
		if ret != test.output {
			t.Errorf("Test %d: Expected return value %t, but got %t", i, test.output, ret)
		}
	}
}

func TestFullDomainFor(t *testing.T) {
	for i, test := range []struct {
		domain    string
		subdomain string
		output    string
	}{
		{"auth.example.org", "abc123", "abc123.auth.example.org"},
		{"auth.example.org.", "abc123", "abc123.auth.example.org"},
		{"auth.example.org", "abc123.", "abc123.auth.example.org"},
		{"auth.example.org", "", "auth.example.org"},
	} {
		ret := fullDomainFor(test.domain, test.subdomain)
		if ret != test.output {
			t.Errorf("Test %d: Expected %q, but got %q", i, test.output, ret)
		}
	}
}
