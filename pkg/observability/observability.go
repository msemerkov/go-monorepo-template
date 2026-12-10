package observability

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/getsentry/sentry-go"
)

type Options struct {
	Component string
	Version   string
	Env       string
	Level     slog.Level
	SentryDSN string
	Writer    io.Writer
}

var (
	initOnce   sync.Once
	initLogger *slog.Logger
	initErr    error
)

// Init configures the process-wide logger and, when SentryDSN is set, the
// Sentry client. Only the first call has an effect; later calls return the
// results of the first one.
func Init(opts Options) (*slog.Logger, error) {
	initOnce.Do(func() {
		var hub *sentry.Hub
		if opts.SentryDSN != "" {
			if err := sentry.Init(ClientOptions(opts)); err != nil {
				initErr = fmt.Errorf("observability: init sentry: %w", err)
			} else {
				hub = sentry.CurrentHub()
			}
		}
		initLogger = NewLogger(opts, hub)
		slog.SetDefault(initLogger)
	})
	return initLogger, initErr
}

func Flush(timeout time.Duration) {
	sentry.Flush(timeout)
}

// ClientOptions keeps the Sentry SDK defaults SendDefaultPII=false and no
// tracing; both fields are left at their zero values on purpose.
func ClientOptions(opts Options) sentry.ClientOptions {
	return sentry.ClientOptions{
		Dsn:         opts.SentryDSN,
		Release:     opts.Version,
		Environment: opts.Env,
		BeforeSend: func(event *sentry.Event, _ *sentry.EventHint) *sentry.Event {
			return scrubEvent(event, opts.Component)
		},
		BeforeBreadcrumb: func(breadcrumb *sentry.Breadcrumb, _ *sentry.BreadcrumbHint) *sentry.Breadcrumb {
			return scrubBreadcrumb(breadcrumb)
		},
	}
}

// NewLogger builds a JSON logger that tags every record with component and
// version and writes timestamps in UTC. With a non-nil hub, records at error
// level are also captured as Sentry events.
func NewLogger(opts Options, hub *sentry.Hub) *slog.Logger {
	w := opts.Writer
	if w == nil {
		w = os.Stdout
	}
	var h slog.Handler = slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level: opts.Level,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey && len(groups) == 0 && a.Value.Kind() == slog.KindTime {
				a.Value = slog.TimeValue(a.Value.Time().UTC())
			}
			return a
		},
	})
	h = h.WithAttrs([]slog.Attr{
		slog.String("component", opts.Component),
		slog.String("version", opts.Version),
	})
	if hub != nil {
		h = &sentryHandler{next: h, hub: hub}
	}
	return slog.New(h)
}

var droppedHeaders = []string{
	"Cookie",
	"Set-Cookie",
	"Authorization",
	"Proxy-Authorization",
	"X-Telegram-Bot-Api-Secret-Token",
	"X-Forwarded-For",
	"X-Real-IP",
	"Forwarded",
	// Keep in sync with internalauth.Header; observability cannot import internalauth.
	"Acme-Assertion",
}

func scrubEvent(event *sentry.Event, component string) *sentry.Event {
	if event == nil {
		return nil
	}
	event.Tags = map[string]string{"component": component}
	event.User = sentry.User{}
	if req := event.Request; req != nil {
		req.Data = ""
		req.Cookies = ""
		req.QueryString = ""
		req.Env = nil
		req.URL = scrubURL(req.URL)
		for name := range req.Headers {
			if isDroppedHeader(name) {
				delete(req.Headers, name)
			}
		}
	}
	for _, breadcrumb := range event.Breadcrumbs {
		scrubBreadcrumb(breadcrumb)
	}
	return event
}

func scrubBreadcrumb(breadcrumb *sentry.Breadcrumb) *sentry.Breadcrumb {
	if breadcrumb == nil || breadcrumb.Data == nil {
		return breadcrumb
	}
	delete(breadcrumb.Data, "http.query")
	if u, ok := breadcrumb.Data["url"].(string); ok {
		breadcrumb.Data["url"] = scrubURL(u)
	}
	return breadcrumb
}

func isDroppedHeader(name string) bool {
	for _, h := range droppedHeaders {
		if strings.EqualFold(name, h) {
			return true
		}
	}
	return false
}

func scrubURL(u string) string {
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	authStart := authorityStart(u)
	if authStart < 0 {
		return u
	}
	authEnd := len(u)
	if slash := strings.IndexByte(u[authStart:], '/'); slash >= 0 {
		authEnd = authStart + slash
	}
	if at := strings.LastIndexByte(u[authStart:authEnd], '@'); at >= 0 {
		return u[:authStart] + u[authStart+at+1:]
	}
	return u
}

func authorityStart(u string) int {
	if i := strings.Index(u, "://"); i > 0 && !strings.ContainsRune(u[:i], '/') {
		return i + 3
	}
	if strings.HasPrefix(u, "//") {
		return 2
	}
	return -1
}

type sentryHandler struct {
	next   slog.Handler
	hub    *sentry.Hub
	attrs  []slog.Attr
	groups []string
}

func (h *sentryHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *sentryHandler) Handle(ctx context.Context, record slog.Record) error {
	err := h.next.Handle(ctx, record)
	if record.Level >= slog.LevelError {
		h.capture(record)
	}
	return err
}

func (h *sentryHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	clone := *h
	clone.next = h.next.WithAttrs(attrs)
	clone.attrs = append(append([]slog.Attr{}, h.attrs...), nest(h.groups, attrs)...)
	return &clone
}

func (h *sentryHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	clone := *h
	clone.next = h.next.WithGroup(name)
	clone.groups = append(append([]string{}, h.groups...), name)
	return &clone
}

// capture sends the record as an event; Event.Extra no longer exists in the
// SDK, so the record attributes travel in the "extra" context.
func (h *sentryHandler) capture(record slog.Record) {
	extra := map[string]any{}
	for _, a := range h.attrs {
		putAttr(extra, a)
	}
	recordAttrs := make([]slog.Attr, 0, record.NumAttrs())
	record.Attrs(func(a slog.Attr) bool {
		recordAttrs = append(recordAttrs, a)
		return true
	})
	for _, a := range nest(h.groups, recordAttrs) {
		putAttr(extra, a)
	}

	event := sentry.NewEvent()
	event.Level = sentry.LevelError
	event.Message = record.Message
	if !record.Time.IsZero() {
		event.Timestamp = record.Time
	}
	if len(extra) > 0 {
		event.Contexts["extra"] = extra
	}
	h.hub.CaptureEvent(event)
}

func nest(groups []string, attrs []slog.Attr) []slog.Attr {
	for i := len(groups) - 1; i >= 0; i-- {
		attrs = []slog.Attr{{Key: groups[i], Value: slog.GroupValue(attrs...)}}
	}
	return attrs
}

func putAttr(m map[string]any, a slog.Attr) {
	v := a.Value.Resolve()
	if v.Kind() != slog.KindGroup {
		if a.Key != "" {
			m[a.Key] = plainValue(v)
		}
		return
	}
	group := v.Group()
	if len(group) == 0 {
		return
	}
	target := m
	if a.Key != "" {
		sub, ok := m[a.Key].(map[string]any)
		if !ok {
			sub = map[string]any{}
			m[a.Key] = sub
		}
		target = sub
	}
	for _, ga := range group {
		putAttr(target, ga)
	}
}

func plainValue(v slog.Value) any {
	switch v.Kind() {
	case slog.KindDuration:
		return v.Duration().String()
	case slog.KindTime:
		return v.Time().UTC().Format(time.RFC3339Nano)
	case slog.KindAny:
		if err, ok := v.Any().(error); ok {
			return err.Error()
		}
		return v.Any()
	default:
		return v.Any()
	}
}
