package netdiag

import (
	"slices"
	"testing"
)

func TestParseScutilProxy(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want SystemProxy
	}{
		{
			name: "http https socks with exceptions and pac disabled",
			out: `<dictionary> {
  ExceptionsList : <array> {
    0 : 127.0.0.1
    1 : 192.0.2.0/24
    2 : 198.51.100/24
    3 : localhost
    4 : *.local
    5 : *.example.com
    6 : <local>
  }
  ExcludeSimpleHostnames : 1
  FTPPassive : 1
  HTTPEnable : 1
  HTTPPort : 7890
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 7890
  HTTPSProxy : 127.0.0.1
  ProxyAutoConfigEnable : 0
  ProxyAutoDiscoveryEnable : 0
  SOCKSEnable : 1
  SOCKSPort : 7891
  SOCKSProxy : 127.0.0.1
}
`,
			want: SystemProxy{
				HTTP:                   "http://127.0.0.1:7890",
				HTTPS:                  "http://127.0.0.1:7890",
				SOCKS:                  "socks5h://127.0.0.1:7891",
				Exceptions:             []string{"127.0.0.1", "192.0.2.0/24", "198.51.100.0/24", "localhost", ".local", ".example.com"},
				ExcludeSimpleHostnames: true,
			},
		},
		{
			name: "socks only ignores disabled http and https with stale host and port",
			out: `<dictionary> {
  HTTPEnable : 0
  HTTPPort : 7890
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 0
  HTTPSPort : 7890
  HTTPSProxy : 127.0.0.1
  ProxyAutoConfigEnable : 0
  SOCKSEnable : 1
  SOCKSPort : 1080
  SOCKSProxy : proxy.example.com
}
`,
			want: SystemProxy{
				SOCKS: "socks5h://proxy.example.com:1080",
			},
		},
		{
			name: "ipv6 proxies including bare bracketed and link-local zone",
			out: `<dictionary> {
  ExceptionsList : <array> {
    0 : [::1]
    1 : 2001:db8::/32
    2 : [2001:db8::5]:8080
  }
  HTTPEnable : 1
  HTTPPort : 7890
  HTTPProxy : ::1
  HTTPSEnable : 1
  HTTPSPort : 8443
  HTTPSProxy : [2001:db8::1]
  SOCKSEnable : 1
  SOCKSPort : 1080
  SOCKSProxy : fe80::1%en0
}
`,
			want: SystemProxy{
				HTTP:       "http://[::1]:7890",
				HTTPS:      "http://[2001:db8::1]:8443",
				SOCKS:      "socks5h://[fe80::1%25en0]:1080",
				Exceptions: []string{"::1", "2001:db8::/32", "[2001:db8::5]:8080"},
			},
		},
		{
			name: "all disabled returns no active proxy",
			out: `<dictionary> {
  ExceptionsList : <array> {
    0 : *.local
  }
  HTTPEnable : 0
  HTTPPort : 7890
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 0
  HTTPSPort : 7890
  HTTPSProxy : 127.0.0.1
  ProxyAutoConfigEnable : 0
  ProxyAutoDiscoveryEnable : 0
  SOCKSEnable : 0
  SOCKSPort : 7890
  SOCKSProxy : 127.0.0.1
}
`,
			want: SystemProxy{
				Exceptions: []string{".local"},
			},
		},
		{
			name: "pac enabled without static proxies returns empty",
			out: `<dictionary> {
  HTTPEnable : 0
  HTTPSEnable : 0
  SOCKSEnable : 0
  ProxyAutoConfigEnable : 1
  ProxyAutoConfigURLString : http://proxy.example.com/proxy.pac
}
`,
			want: SystemProxy{},
		},
		{
			name: "pac enabled alongside manual proxies skips manual injection",
			out: `<dictionary> {
  ExceptionsList : <array> {
    0 : *.local
  }
  HTTPEnable : 1
  HTTPPort : 7890
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 7890
  HTTPSProxy : 127.0.0.1
  SOCKSEnable : 1
  SOCKSPort : 7890
  SOCKSProxy : 127.0.0.1
  ProxyAutoConfigEnable : 1
  ProxyAutoConfigURLString : http://proxy.example.com/proxy.pac
}
`,
			want: SystemProxy{},
		},
		{
			name: "wpad enabled alongside manual proxies skips manual injection",
			out: `<dictionary> {
  HTTPEnable : 1
  HTTPPort : 7890
  HTTPProxy : 127.0.0.1
  ProxyAutoDiscoveryEnable : 1
}
`,
			want: SystemProxy{},
		},
		{
			name: "drops bare exact domains while keeping wildcard suffixes ips cidrs and localhost",
			out: `<dictionary> {
  ExceptionsList : <array> {
    0 : example.org
    1 : api.example.com
    2 : example.org:8443
    3 : intranet
    4 : *.example.org
    5 : .example.net
    6 : *.example.org:8443
    7 : localhost
    8 : localhost:8080
    9 : 127.0.0.1:9000
    10 : 192.0.2.0/24
  }
  HTTPEnable : 1
  HTTPPort : 7890
  HTTPProxy : 127.0.0.1
}
`,
			want: SystemProxy{
				HTTP:       "http://127.0.0.1:7890",
				Exceptions: []string{".example.org", ".example.net", ".example.org:8443", "localhost", "localhost:8080", "127.0.0.1:9000", "192.0.2.0/24"},
			},
		},
		{
			name: "ignores nested scoped dictionary and unrelated arrays",
			out: `<dictionary> {
  OtherList : <array> {
    0 : *.unrelated.example.com
  }
  ExceptionsList : <array> {
    0 : *.example.org
  }
  __SCOPED__ : <dictionary> {
    en0 : <dictionary> {
      HTTPEnable : 0
      HTTPPort : 9999
      HTTPProxy : 203.0.113.9
      ExceptionsList : <array> {
        0 : *.scoped.example.com
      }
    }
  }
  HTTPEnable : 1
  HTTPPort : 7890
  HTTPProxy : 127.0.0.1
}
`,
			want: SystemProxy{
				HTTP:       "http://127.0.0.1:7890",
				Exceptions: []string{".example.org"},
			},
		},
		{
			name: "filters invalid ports hosts and malformed exceptions without dropping valid peers",
			out: "<dictionary> {\r\n" +
				"  ExceptionsList : <array> {\r\n" +
				"    0 : *.local\r\n" +
				"    1 : <local>\r\n" +
				"    2 : *.\r\n" +
				"    3 : foo*bar\r\n" +
				"    4 : bad host\r\n" +
				"    5 : a,b\r\n" +
				"    6 : example.com/path\r\n" +
				"    7 : 192.0.2.0/99\r\n" +
				"    8 : ctrl\x07host\r\n" +
				"    9 : localhost:8080\r\n" +
				"  }\r\n" +
				"  HTTPEnable : 1\r\n" +
				"  HTTPPort : 0\r\n" +
				"  HTTPProxy : 127.0.0.1\r\n" +
				"  HTTPSEnable : 1\r\n" +
				"  HTTPSPort : 8080\r\n" +
				"  HTTPSProxy : 127.0.0.1\r\n" +
				"  SOCKSEnable : 1\r\n" +
				"  SOCKSPort : 65536\r\n" +
				"  SOCKSProxy : 127.0.0.1\r\n" +
				"}\r\n",
			want: SystemProxy{
				HTTPS:      "http://127.0.0.1:8080",
				Exceptions: []string{".local", "localhost:8080"},
			},
		},
		{
			name: "empty or garbage output returns empty",
			out:  "not a scutil dictionary\nHTTPEnable : 1\nHTTPProxy : 127.0.0.1\nHTTPPort : 7890\n",
			want: SystemProxy{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseScutilProxy(tc.out)
			if got.HTTP != tc.want.HTTP ||
				got.HTTPS != tc.want.HTTPS ||
				got.SOCKS != tc.want.SOCKS ||
				got.ExcludeSimpleHostnames != tc.want.ExcludeSimpleHostnames ||
				!slices.Equal(got.Exceptions, tc.want.Exceptions) {
				t.Fatalf("ParseScutilProxy() =\n  %+v\nwant\n  %+v", got, tc.want)
			}
		})
	}
}
