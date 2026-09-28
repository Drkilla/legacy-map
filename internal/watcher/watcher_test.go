package watcher

import "testing"

func TestDetectURIFromFilename(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"trace.2947952957._ping_XDEBUG_TRACE=1.1790587016.457616.xt", "/ping"},
		{"trace.2947952957._ping_background=1.1790587806.692504.xt", "/ping?background=1"},
		{"trace.2947952957._catalog_prices_XDEBUG_TRACE=1_lines=1900000.1790588866.510589.xt", "/catalog/prices?lines=1900000"},
		{"trace.2947952957._cart_7_items_2_XDEBUG_TRACE=1.1790587016.483119.xt", "/cart/7/items/2"},
		{"trace.2947952957._admin_constants_list-update.1790500300.000005.xt", "/admin/constants/list-update"},
		{"trace.1790588139._ping_XDEBUG_TRACE=1.xt", "/ping"},
		{"/some/dir/trace.1234._api_login.1790500300.000005.xt.gz", "/api/login"},
		{"trace.4013607337..1790588707.645144.xt", ""},
		{"trace.2947952957.index_php.1790588730.127420.xt", ""},
		{"trace.4013607337.xt", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			method, uri := DetectURIFromFilename(c.name)
			if method != "" {
				t.Errorf("method = %q, want empty", method)
			}
			if uri != c.want {
				t.Errorf("uri = %q, want %q", uri, c.want)
			}
		})
	}
}

func TestRunIDFromFilename(t *testing.T) {
	cases := map[string]string{
		"trace.2947952957._cart_7_items_2_XDEBUG_TRACE=lm-3f2a9c7e5b1d0a44.1790587016.483119.xt": "lm-3f2a9c7e5b1d0a44",
		"trace.2947952957._ping_XDEBUG_TRACE=1.1790587016.457616.xt":                             "",
		"trace.2947952957._ping_background=1.1790587806.692504.xt":                               "",
		"lm-run.lm-00ff00ff00ff00ff.xt.gz":                                                       "lm-00ff00ff00ff00ff",
	}
	for name, want := range cases {
		if got := RunIDFromFilename(name); got != want {
			t.Errorf("RunIDFromFilename(%q) = %q, want %q", name, got, want)
		}
	}
}
