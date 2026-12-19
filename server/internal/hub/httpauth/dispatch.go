package httpauth

import (
	"net/http"
	"strings"
)

func CenterLogins(browser, password, next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case strings.HasPrefix(request.URL.Path, "/api/v1/auth/browser-login/"):
			browser.ServeHTTP(writer, request)
		case strings.HasPrefix(request.URL.Path, "/api/v1/auth/password/"):
			password.ServeHTTP(writer, request)
		default:
			next.ServeHTTP(writer, request)
		}
	})
}
