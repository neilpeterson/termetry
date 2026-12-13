package adx

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/connect/kql"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/guard"
)

// maxBody bounds an answer: a bigger one is an error, never cut silently.
const maxBody = 64 << 20

// Error is a failed query, worded for the pane.
type Error struct {
	Msg    string
	Detail string        // the cluster's own explanation (connect.Explained)
	Wait   time.Duration // a throttled read: how long to back off
	Err    error
}

func (e *Error) Error() string        { return e.Msg }
func (e *Error) Unwrap() error        { return e.Err }
func (e *Error) ErrorDetail() string  { return e.Detail }
func (e *Error) Delay() time.Duration { return e.Wait }

// Query runs one query for w.
func (c *Connection) Query(ctx context.Context, q connect.Query, w data.Window) ([]frame.Frame, error) {
	v, err := readQuery(q.Fields)
	if err != nil {
		return nil, err
	}
	db := c.databaseOf(v)
	if db == "" {
		return nil, errors.New("an adx query needs database (on the query or its connection)")
	}
	text, limit := kql.Windowed(v.KQL, w, kql.RowCap)
	t, err := c.post(ctx, db, text)
	if err != nil {
		return nil, err
	}
	f := kql.Frame(t.cols, t.rows, c.clock())
	connect.AggregationsFromNames(&f)
	if kql.UsesGrain(v.KQL) { // only a query that bins by _grain is a time series
		f.Meta.Type, f.Meta.Grain = frame.SeriesLong, w.Grain
	}
	if len(t.rows) >= limit {
		f.Meta.Capped = limit
	}
	return []frame.Frame{f}, nil
}

// request is the query endpoint's body.
type request struct {
	DB         string     `json:"db"`
	CSL        string     `json:"csl"`
	Properties properties `json:"properties"`
}

type properties struct {
	Options map[string]any `json:"Options"`
}

// table is the primary result.
type table struct {
	cols []kql.Column
	rows [][]any
}

// post sends text to the query endpoint and returns the primary result.
func (c *Connection) post(ctx context.Context, db, text string) (table, error) {
	body, _ := json.Marshal(request{DB: db, CSL: text, Properties: properties{Options: map[string]any{
		"request_readonly":            true, // the cluster refuses anything that writes
		"results_progressive_enabled": false,
		"request_app_name":            config.Name,
	}}})
	u := *c.cluster
	u.Path = QueryPath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return table{}, err
	}
	reqID := config.Name + ";" + requestID()
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("x-ms-app", config.Name)
	req.Header.Set("x-ms-client-request-id", reqID)
	resp, err := c.client.Do(req)
	if err != nil {
		var signIn interface{ SignInCommand() string }
		switch {
		case errors.As(err, &signIn) && signIn.SignInCommand() != "":
			return table{}, errors.Unwrap(err) // the signer's own error, not url.Error's wrapping
		case errors.Is(err, guard.ErrBlocked):
			return table{}, &Error{Msg: firstLine(err), Err: err}
		case ctx.Err() != nil:
			return table{}, ctx.Err()
		}
		return table{}, &Error{Msg: "can't reach " + c.cluster.Host + ": " + cause(err), Err: err}
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return table{}, &Error{Msg: "can't read " + c.cluster.Host + "'s answer: " + firstLine(err), Err: err}
	}
	if len(b) > maxBody {
		return table{}, &Error{Msg: "the answer is larger than 64 MB: narrow the query (fewer columns, or summarize)"}
	}
	if resp.StatusCode != http.StatusOK {
		return table{}, c.explain(resp, b, db, reqID)
	}
	t, err := readAnswer(b)
	if err != nil {
		var e *Error
		if errors.As(err, &e) {
			e.Detail = withRequest(e.Detail, reqID)
			return table{}, e
		}
		return table{}, &Error{Msg: c.cluster.Host + " didn't answer like a Data Explorer cluster (check cluster)", Detail: firstLine(err), Err: err}
	}
	return t, nil
}

// requestID is a random ID for x-ms-client-request-id, which the cluster
// logs, so a failed query can be found.
func requestID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// ---------- the answer ----------

// dataFrame is one frame of the v2 answer: a header, tables, a
// completion.
type dataFrame struct {
	FrameType    string            `json:"FrameType"`
	TableKind    string            `json:"TableKind"`
	Columns      []column          `json:"Columns"`
	Rows         []json.RawMessage `json:"Rows"`
	HasErrors    bool              `json:"HasErrors"`
	Cancelled    bool              `json:"Cancelled"`
	OneApiErrors []oneAPIError     `json:"OneApiErrors"`
}

type column struct {
	Name string `json:"ColumnName"`
	Type string `json:"ColumnType"`
}

// oneAPIError is how the cluster reports a failure, in an error answer and
// inside a 200's frames.
type oneAPIError struct {
	Error apiError `json:"error"`
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Type    string `json:"@type"`
	Detail  string `json:"@message"`
	Context struct {
		ActivityID string `json:"activityId"`
	} `json:"@context"`
}

// readAnswer finds the primary result in a v2 answer. A query that failed
// part way (an error row, or a completion with errors) fails as a whole.
func readAnswer(b []byte) (table, error) {
	var frames []dataFrame
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&frames); err != nil {
		return table{}, err
	}
	var t *table
	sawHeader := false
	for _, f := range frames {
		switch f.FrameType {
		case "DataSetHeader":
			sawHeader = true
		case "DataTable":
			if f.TableKind != "PrimaryResult" || t != nil {
				continue
			}
			t = &table{}
			for _, col := range f.Columns {
				t.cols = append(t.cols, kql.Column{Name: col.Name, Type: col.Type})
			}
			for _, raw := range f.Rows {
				row, err := readRow(raw)
				if err != nil {
					return table{}, err
				}
				t.rows = append(t.rows, row)
			}
		case "DataSetCompletion":
			if f.HasErrors || f.Cancelled {
				if len(f.OneApiErrors) > 0 {
					return table{}, queryError(f.OneApiErrors[0].Error)
				}
				return table{}, &Error{Msg: "the query failed on the cluster"}
			}
		}
	}
	if !sawHeader {
		return table{}, errors.New("no DataSetHeader")
	}
	if t == nil {
		return table{}, errors.New("no primary result")
	}
	return *t, nil
}

// readRow is one row: an array of values, or an object reporting an error
// partway through.
func readRow(raw json.RawMessage) ([]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if t := bytes.TrimSpace(raw); len(t) > 0 && t[0] == '{' {
		var e struct {
			OneApiErrors []oneAPIError `json:"OneApiErrors"`
		}
		dec.Decode(&e)
		if len(e.OneApiErrors) > 0 {
			return nil, queryError(e.OneApiErrors[0].Error)
		}
		return nil, &Error{Msg: "the query failed on the cluster"}
	}
	var row []any
	if err := dec.Decode(&row); err != nil {
		return nil, err
	}
	return row, nil
}

// ---------- errors ----------

// explain turns an error answer into an error for the user.
func (c *Connection) explain(resp *http.Response, b []byte, db, reqID string) error {
	var o oneAPIError
	json.Unmarshal(b, &o)
	e := o.Error
	host := c.cluster.Host
	detail := withRequest(e.Detail, reqID)
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		if err := c.signer.Refused(); err != nil {
			return err
		}
		return &Error{Msg: host + " refused the sign-in: run az login", Detail: detail}
	case http.StatusForbidden:
		return &Error{Msg: "no read access to database " + db + " on " + host + ": it needs the Viewer role on the database", Detail: detail}
	case http.StatusNotFound:
		return &Error{Msg: "not found: " + host + " has no Data Explorer query API (check cluster)", Detail: detail}
	case http.StatusTooManyRequests:
		return &Error{Msg: "refresh delayed: " + host + " is busy", Wait: retryAfter(resp.Header), Detail: detail}
	}
	if e.Message != "" || e.Detail != "" {
		qe := queryError(e)
		var ae *Error
		if errors.As(qe, &ae) && resp.StatusCode != http.StatusBadRequest && !strings.Contains(ae.Msg, "timed out") && !strings.HasPrefix(ae.Msg, "not found") {
			ae.Msg = fmt.Sprintf("%s answered %d: %s", host, resp.StatusCode, ae.Msg)
		}
		if ae != nil {
			ae.Detail = withRequest(ae.Detail, reqID)
		}
		return qe
	}
	return &Error{Msg: fmt.Sprintf("%s answered %d: %s", host, resp.StatusCode, http.StatusText(resp.StatusCode)), Detail: detail}
}

// queryError words a failure the cluster explained: a timeout, a missing
// database or table, a KQL error.
func queryError(e apiError) error {
	msg := firstLineOf(e.Detail)
	if msg == "" {
		msg = firstLineOf(e.Message)
	}
	detail := e.Detail
	if e.Context.ActivityID != "" {
		detail = strings.TrimSpace(detail + "\nActivityId: " + e.Context.ActivityID)
	}
	low := strings.ToLower(e.Type + " " + e.Code + " " + msg)
	msg = short(msg)
	switch {
	case strings.Contains(low, "timeout"):
		return &Error{Msg: "the query timed out: make it cheaper, or use a shorter range", Detail: detail}
	case strings.Contains(low, "of kind 'database' was not found"):
		return &Error{Msg: "not found: " + msg, Detail: detail}
	case strings.Contains(low, "limitsexceeded"), strings.Contains(low, "e_query_result_set_too_large"):
		return &Error{Msg: "the query hit the cluster's limits: " + msg, Detail: detail}
	}
	return &Error{Msg: "KQL error: " + msg, Detail: detail}
}

// withRequest adds the client request ID to a detail, for a support
// ticket or the cluster's own logs.
func withRequest(detail, reqID string) string {
	if strings.Contains(detail, reqID) {
		return detail
	}
	return strings.TrimSpace(detail + "\nClientRequestId: " + reqID)
}

func retryAfter(h http.Header) time.Duration {
	if n, err := strconv.Atoi(h.Get("Retry-After")); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	return 30 * time.Second
}

// short cuts a message for the pane at 200 characters; the whole of it
// stays in the detail.
func short(s string) string {
	if r := []rune(s); len(r) > 200 {
		return strings.TrimSpace(string(r[:200])) + "…"
	}
	return s
}

func firstLineOf(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func firstLine(err error) string { return firstLineOf(err.Error()) }

// cause is a transport error without Go's "Post \"url\": " prefix.
func cause(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		return firstLine(ue.Err)
	}
	return firstLine(err)
}
