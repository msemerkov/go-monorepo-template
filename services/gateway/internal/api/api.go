package api

import (
	"net/http"

	"example.com/acme/pkg/httpx"
	"example.com/acme/pkg/service"
	"example.com/acme/services/gateway/internal/status"
)

func Routes(mux *http.ServeMux, rt service.Runtime) {
	checker := status.New(&http.Client{}, rt.Config.Upstreams, rt.Config.UpstreamTimeout, rt.Logger)
	Register(mux, checker)
}

func Register(mux *http.ServeMux, checker *status.Checker) {
	mux.HandleFunc("/api/healthz", httpx.Method(http.MethodGet, func(w http.ResponseWriter, _ *http.Request) {
		httpx.OK(w)
	}))
	mux.HandleFunc("/api/system/status", httpx.Method(http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, checker.Check(r.Context()))
	}))
	mux.HandleFunc("/api/", httpx.NotFound)
}
