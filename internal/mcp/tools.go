package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/AbrahamCete/transparencia-cli/internal/jsonx"
	"github.com/AbrahamCete/transparencia-cli/internal/portal"
	"github.com/AbrahamCete/transparencia-cli/internal/rpt"
	"github.com/AbrahamCete/transparencia-cli/internal/safe"
)

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolAnnotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

type toolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema map[string]any  `json:"inputSchema"`
	Annotations toolAnnotations `json:"annotations"`
}

type toolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolCallResult struct {
	Content []toolContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

func parseObjectNoDuplicateKeys(raw []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("expected JSON object")
	}
	fields := make(map[string]json.RawMessage)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, errors.New("expected string key")
		}
		if _, exists := fields[key]; exists {
			return nil, errors.New("duplicate key")
		}
		if len(fields) >= maxMCPObjectKeys {
			return nil, errors.New("object key limit exceeded")
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return nil, err
		}
		fields[key] = val
	}
	endTok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != '}' {
		return nil, errors.New("unterminated JSON object")
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, errors.New("unexpected trailing tokens")
	}
	return fields, nil
}

func validateMetaObject(raw json.RawMessage) error {
	trimmed := trimJSONWhitespace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("_meta must be a JSON object")
	}
	fields, err := parseObjectNoDuplicateKeys(trimmed)
	if err != nil {
		return err
	}
	if v, ok := fields["progressToken"]; ok && !isValidProgressToken(v) {
		return errors.New("_meta.progressToken must be a string or integer")
	}
	return nil
}

func isValidProgressToken(raw json.RawMessage) bool {
	tv := trimJSONWhitespace(raw)
	if len(tv) == 0 {
		return false
	}
	if tv[0] == '"' {
		if jsonx.HasUnpairedSurrogateEscape(tv) {
			return false
		}
		var s string
		return json.Unmarshal(tv, &s) == nil
	}
	if (tv[0] >= '0' && tv[0] <= '9') || tv[0] == '-' {
		_, err := jsonx.ParseExactJSONInt64(tv)
		return err == nil
	}
	return false
}

func validateEmptyObjectParams(raw json.RawMessage) error {
	trimmed := trimJSONWhitespace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("params must be a JSON object")
	}
	fields, err := parseObjectNoDuplicateKeys(trimmed)
	if err != nil {
		return err
	}
	for k, v := range fields {
		if k != "_meta" {
			return errors.New("unexpected parameter")
		}
		if err := validateMetaObject(v); err != nil {
			return err
		}
	}
	return nil
}

func validateToolsListParams(raw json.RawMessage) error {
	trimmed := trimJSONWhitespace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("params must be a JSON object")
	}
	fields, err := parseObjectNoDuplicateKeys(trimmed)
	if err != nil {
		return err
	}
	for k, v := range fields {
		switch k {
		case "_meta":
			if err := validateMetaObject(v); err != nil {
				return err
			}
		case "cursor":
			s, err := decodeString(v, "cursor")
			if err != nil {
				return errors.New("cursor must be a string")
			}
			if s != "" {
				return errors.New("invalid cursor: tools/list does not support pagination")
			}
		default:
			return errors.New("unexpected parameter")
		}
	}
	return nil
}

func validateClientCapabilities(raw json.RawMessage) error {
	trimmed := trimJSONWhitespace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("capabilities must be a JSON object")
	}
	fields, err := parseObjectNoDuplicateKeys(trimmed)
	if err != nil {
		return err
	}
	if rawRoots, ok := fields["roots"]; ok {
		tr := trimJSONWhitespace(rawRoots)
		if len(tr) == 0 || tr[0] != '{' {
			return errors.New("capabilities.roots must be a JSON object")
		}
		rootsFields, err := parseObjectNoDuplicateKeys(tr)
		if err != nil {
			return fmt.Errorf("capabilities.roots: %w", err)
		}
		if rawLC, okLC := rootsFields["listChanged"]; okLC {
			tlc := trimJSONWhitespace(rawLC)
			if !bytes.Equal(tlc, []byte("true")) && !bytes.Equal(tlc, []byte("false")) {
				return errors.New("capabilities.roots.listChanged must be a boolean")
			}
		}
	}
	for _, key := range []string{"sampling", "elicitation", "experimental"} {
		if rawVal, ok := fields[key]; ok {
			tv := trimJSONWhitespace(rawVal)
			if len(tv) == 0 || tv[0] != '{' {
				return fmt.Errorf("capabilities.%s must be a JSON object", key)
			}
		}
	}
	return nil
}

func handleInitialize(id json.RawMessage, version string, rawParams json.RawMessage, hasParams bool) (rpcResponse, bool) {
	if !hasParams {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: params object is required"}}, false
	}
	trimmed := trimJSONWhitespace(rawParams)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: expected JSON object"}}, false
	}
	fields, err := parseObjectNoDuplicateKeys(trimmed)
	if err != nil {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: " + err.Error()}}, false
	}
	if rawMeta, ok := fields["_meta"]; ok {
		if err := validateMetaObject(rawMeta); err != nil {
			return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: " + err.Error()}}, false
		}
	}
	rawProto, okProto := fields["protocolVersion"]
	if !okProto {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: protocolVersion must be a non-empty string"}}, false
	}
	protoReq, err := decodeString(rawProto, "protocolVersion")
	if err != nil || strings.TrimSpace(protoReq) == "" {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: protocolVersion must be a non-empty string"}}, false
	}
	rawCaps, okCaps := fields["capabilities"]
	if !okCaps {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: capabilities must be a JSON object"}}, false
	}
	if err := validateClientCapabilities(rawCaps); err != nil {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: " + err.Error()}}, false
	}
	rawClient, okClient := fields["clientInfo"]
	trimmedClient := trimJSONWhitespace(rawClient)
	if !okClient || len(trimmedClient) == 0 || trimmedClient[0] != '{' {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: clientInfo must be a JSON object"}}, false
	}
	clientFields, err := parseObjectNoDuplicateKeys(trimmedClient)
	if err != nil {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: clientInfo: " + err.Error()}}, false
	}
	rn, okN := clientFields["name"]
	if !okN {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: clientInfo.name must be a non-empty string"}}, false
	}
	clientName, err := decodeString(rn, "clientInfo.name")
	if err != nil || strings.TrimSpace(clientName) == "" {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: clientInfo.name must be a non-empty string"}}, false
	}
	rv, okV := clientFields["version"]
	if !okV {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: clientInfo.version must be a non-empty string"}}, false
	}
	clientVer, err := decodeString(rv, "clientInfo.version")
	if err != nil || strings.TrimSpace(clientVer) == "" {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: clientInfo.version must be a non-empty string"}}, false
	}
	proto := defaultProtocolVersion
	if supportedProtocolVersions[protoReq] {
		proto = protoReq
	}
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: map[string]any{
			"protocolVersion": proto,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "transparencia-cli", "version": version},
		},
	}, true
}

type props = map[string]any

func objectSchema(required []string, properties props) map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             required,
		"properties":           properties,
	}
}

// withPaging adds the shared limit and offset arguments.
func withPaging(p props) props {
	p["limit"] = props{"type": "integer", "minimum": 1, "maximum": portal.MaxLimit, "description": fmt.Sprintf("Rows per page (default %d).", portal.DefaultLimit)}
	p["offset"] = props{"type": "integer", "minimum": 0, "maximum": portal.MaxOffset, "description": "Matching rows to skip (default 0). Pass next_offset from the previous page."}
	return p
}

func textProp(description string) props {
	return props{"type": "string", "minLength": 1, "maxLength": portal.MaxQueryLength, "description": description}
}

// readOnly are the annotations of every tool.
var readOnly = toolAnnotations{ReadOnlyHint: true, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: true}

func listTools() []toolDefinition { return append(portalTools(), rptTools()...) }

func portalTools() []toolDefinition {
	const caveats = " One export of the portal holds at most 2,000 rows: if truncated is true, the rows are NOT the complete set, so narrow the filters and never count, add up, or rank them. portal_total is the true number of records, and base_portal_total the number before the portal's own text search preselected them. Always read the warnings array. Missing values are null, never 0."
	const purpose = " The portal publishes these records for the public scrutiny of public office. Use them for that purpose, not to build profiles of individuals."
	search := func(extra props) props {
		p := withPaging(props{
			"ministry": textProp("Current department, such as Igualdad, Presidencia del Gobierno, or a DIR3 code such as E05071601 (not interchangeable with RPT body codes or acronyms). Its predecessors are included. An ambiguous name returns the candidates."),
			"query":    textProp("Words that must all occur as whole words in the published columns of a row. Case and accents are ignored."),
		})
		for name, prop := range extra {
			p[name] = prop
		}
		return p
	}
	return []toolDefinition{
		{
			Name:        "transparencia_salaries",
			Description: "Gross annual pay in euros of the senior posts (altos cargos) of the Spanish central government, by post, body, ministry, and year. There are no names of persons. The text of a post says if the amount covers only part of a year. Pass ministry, year, or query: without them the result is truncated. A query without a year reads every year and can take up to a minute." + caveats,
			InputSchema: objectSchema([]string{}, search(props{
				"year": props{"type": "integer", "minimum": portal.MinYear, "maximum": portal.MaxYear, "description": "Year of the pay, 2013 or later."},
			})),
			Annotations: readOnly,
		},
		{
			Name:        "transparencia_agreements",
			Description: "Agreements (convenios) and management assignments (encomiendas) of the Spanish central government: title, ministry, type, and whether they are active. There are about 50,000, so pass a ministry and active. In a large set the portal's own search preselects by one word of the query and distinguishes accents in some words, so write Spanish words with their accents." + caveats,
			InputSchema: objectSchema([]string{}, search(props{
				"active": props{"type": "boolean", "description": "true returns only active agreements, false only those that are no longer active. Both by default."},
			})),
			Annotations: readOnly,
		},
		{
			Name:        "transparencia_revolving_door",
			Description: "Authorisations for private activities of former senior officials of the Spanish central government: name, former post, ministry, company or activity, and dates. The ministry column has the name of its time." + purpose + caveats,
			InputSchema: objectSchema([]string{}, search(props{
				"company": textProp("Words that must all occur as whole words in the company or activity."),
			})),
			Annotations: readOnly,
		},
		{
			Name:        "transparencia_severance",
			Description: "Compensation in euros that former senior officials of the Spanish central government received after leaving office: name, former post, ministry, dates, and monthly and total amounts." + purpose + caveats,
			InputSchema: objectSchema([]string{}, search(nil)),
			Annotations: readOnly,
		},
	}
}

func parseStrictArgs(raw json.RawMessage, allowed map[string]bool) (map[string]json.RawMessage, error) {
	trimmed := trimJSONWhitespace(raw)
	if len(trimmed) == 0 {
		return map[string]json.RawMessage{}, nil
	}
	if trimmed[0] != '{' {
		return nil, errors.New("arguments must be a JSON object")
	}
	fields, err := parseObjectNoDuplicateKeys(trimmed)
	if err != nil {
		return nil, err
	}
	for k, v := range fields {
		if !allowed[k] {
			return nil, errors.New("unknown argument")
		}
		if bytes.Equal(trimJSONWhitespace(v), []byte("null")) {
			return nil, fmt.Errorf("argument %q must not be null", k)
		}
	}
	return fields, nil
}

func decodeString(raw json.RawMessage, name string) (string, error) {
	trimmed := trimJSONWhitespace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return "", fmt.Errorf("argument %q must be a string", name)
	}
	if jsonx.HasUnpairedSurrogateEscape(trimmed) {
		return "", fmt.Errorf("argument %q contains an unpaired UTF-16 surrogate escape", name)
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", fmt.Errorf("argument %q must be a string", name)
	}
	return s, nil
}

func decodeIntegral(raw json.RawMessage, name string, minVal, maxVal int) (int, error) {
	trimmed := trimJSONWhitespace(raw)
	n, err := jsonx.ParseExactJSONInt64(trimmed)
	if err != nil {
		return 0, fmt.Errorf("argument %q must be an integer", name)
	}
	if n < int64(minVal) || n > int64(maxVal) {
		return 0, fmt.Errorf("argument %q must be an integer between %d and %d", name, minVal, maxVal)
	}
	return int(n), nil
}

func invalidParamsError(id json.RawMessage, msg string) rpcResponse {
	return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: boundErrorMessage("invalid arguments: " + msg)}}
}

type boundedRawBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *boundedRawBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.limit {
		return 0, errFrameTooLarge
	}
	return b.buf.Write(p)
}

// responseTooLarge is the short tool error that replaces an oversized result.
func responseTooLarge(id json.RawMessage, maxBytes int) rpcResponse {
	text := fmt.Sprintf(`{"error":{"code":"response_too_large","message":"response exceeded %d-byte output limit; retry with a smaller limit or a narrower filter"}}`, maxBytes)
	return rpcResponse{JSONRPC: "2.0", ID: id, Result: toolCallResult{Content: []toolContent{{Type: "text", Text: text}}, IsError: true}}
}

// toolJSONResponse encodes tool results as compact JSON inside content[0].text. The encoder
// holds the whole payload in memory before its first write, so the limit here only replaces
// oversized responses. The portal and rpt packages bound the text of each result beforehand.
func toolJSONResponse(id json.RawMessage, payload any, isError bool, maxBytes int) rpcResponse {
	if maxBytes <= 0 {
		maxBytes = maxResponseFrameBytes
	}
	bb := &boundedRawBuffer{limit: maxBytes}
	enc := json.NewEncoder(bb)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		if errors.Is(err, errFrameTooLarge) {
			return responseTooLarge(id, maxBytes)
		}
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32603, Message: "failed to encode tool response"}}
	}
	text := strings.TrimSuffix(bb.buf.String(), "\n")
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: toolCallResult{
			Content: []toolContent{{Type: "text", Text: text}},
			IsError: isError,
		},
	}
}

func mapDomainError(id json.RawMessage, err error, maxBytes int) rpcResponse {
	var valErr *portal.ValidationError
	if errors.As(err, &valErr) {
		return invalidParamsError(id, valErr.Message)
	}
	var nfErr *portal.NotFoundError
	if errors.As(err, &nfErr) {
		return toolJSONResponse(id, map[string]any{
			"error": map[string]any{
				"code":    "not_found",
				"message": safe.BoundRedacted(nfErr.Message, 512),
			},
		}, true, maxBytes)
	}
	var upErr *portal.UpstreamError
	if errors.As(err, &upErr) {
		code := "upstream_error"
		if upErr.Blocked {
			code = "rate_limited"
		}
		errObj := map[string]any{
			"code":    code,
			"message": safe.BoundRedacted(upErr.Message, 512),
		}
		if upErr.StatusCode > 0 {
			errObj["status_code"] = upErr.StatusCode
		}
		if upErr.RetryAfter != "" {
			errObj["retry_after"] = safe.BoundRedacted(upErr.RetryAfter, 64)
		}
		return toolJSONResponse(id, map[string]any{"error": errObj}, true, maxBytes)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return toolJSONResponse(id, map[string]any{
			"error": map[string]any{
				"code":    "timeout",
				"message": "request timed out",
			},
		}, true, maxBytes)
	}
	return toolJSONResponse(id, map[string]any{
		"error": map[string]any{
			"code":    "internal_error",
			"message": safe.BoundRedacted(err.Error(), 512),
		},
	}, true, maxBytes)
}

// toolRun executes a tool call whose arguments are already valid.
type toolRun func(context.Context, Clients) (any, error)

// prepareToolCall checks the parameters of a tool call without any I/O. It returns either
// the call to run or the error response.
func prepareToolCall(id json.RawMessage, rawParams json.RawMessage) (toolRun, *rpcResponse) {
	trimmed := trimJSONWhitespace(rawParams)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, &rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid tools/call params: expected JSON object"}}
	}
	topFields, err := parseObjectNoDuplicateKeys(trimmed)
	if err != nil {
		return nil, &rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid tools/call params: " + err.Error()}}
	}
	var (
		name    string
		rawArgs json.RawMessage
		hasName bool
		hasArgs bool
	)
	for k, v := range topFields {
		switch k {
		case "name":
			s, err := decodeString(v, "name")
			if err != nil || strings.TrimSpace(s) == "" || !utf8.ValidString(s) {
				return nil, &rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid tools/call params: name must be a non-empty string"}}
			}
			name, hasName = s, true
		case "arguments":
			rawArgs, hasArgs = v, true
		case "_meta":
			if err := validateMetaObject(v); err != nil {
				return nil, &rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid tools/call params: " + err.Error()}}
			}
		default:
			return nil, &rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid tools/call params: unexpected parameter"}}
		}
	}
	if !hasName {
		return nil, &rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid tools/call params: name is required"}}
	}
	if !hasArgs {
		rawArgs = json.RawMessage(`{}`)
	}
	if trimmedArgs := trimJSONWhitespace(rawArgs); len(trimmedArgs) == 0 || trimmedArgs[0] != '{' {
		return nil, &rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid tools/call params: arguments must be a JSON object"}}
	}
	prepare, ok := toolHandlers[name]
	if !ok {
		return nil, &rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid tools/call params: unknown tool"}}
	}
	run, err := prepare(rawArgs)
	if err != nil {
		resp := mapDomainError(id, err, maxResponseFrameBytes)
		return nil, &resp
	}
	return run, nil
}

func runToolCall(ctx context.Context, clients Clients, id json.RawMessage, run toolRun, maxBytes int) rpcResponse {
	res, err := run(ctx, clients)
	if err != nil {
		return mapDomainError(id, err, maxBytes)
	}
	return toolJSONResponse(id, res, false, maxBytes)
}

// toolHandlers decode their arguments strictly and validate the query. They do no I/O.
var toolHandlers = map[string]func(json.RawMessage) (toolRun, error){
	"transparencia_salaries": func(raw json.RawMessage) (toolRun, error) {
		var year int
		q, err := decodeQuery(raw, arguments{"year": &year})
		if err != nil {
			return nil, err
		}
		q.Year = year
		return func(ctx context.Context, c Clients) (any, error) { return c.Portal.Salaries(ctx, q) }, q.Validate()
	},
	"transparencia_agreements": func(raw json.RawMessage) (toolRun, error) {
		var active *bool
		q, err := decodeQuery(raw, arguments{"active": &active})
		if err != nil {
			return nil, err
		}
		q.Active = active
		return func(ctx context.Context, c Clients) (any, error) { return c.Portal.Agreements(ctx, q) }, q.Validate()
	},
	"transparencia_revolving_door": func(raw json.RawMessage) (toolRun, error) {
		var company string
		q, err := decodeQuery(raw, arguments{"company": &company})
		if err != nil {
			return nil, err
		}
		q.Company = company
		return func(ctx context.Context, c Clients) (any, error) { return c.Portal.RevolvingDoor(ctx, q) }, q.Validate()
	},
	"transparencia_severance": func(raw json.RawMessage) (toolRun, error) {
		q, err := decodeQuery(raw, arguments{})
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, c Clients) (any, error) { return c.Portal.Severance(ctx, q) }, q.Validate()
	},
	"transparencia_rpt_search_posts":    prepareRPTSearch,
	"transparencia_rpt_get_post":        prepareRPTPost,
	"transparencia_rpt_vacancy_summary": prepareRPTVacancies,
	"transparencia_rpt_explain_key":     prepareRPTKeys,
}

// decodeQuery reads the arguments that every active publicity tool has, together with those in extra.
func decodeQuery(raw json.RawMessage, extra arguments) (portal.Query, error) {
	q := portal.Query{Limit: portal.DefaultLimit}
	extra["ministry"], extra["query"], extra["limit"], extra["offset"] = &q.Ministry, &q.Text, &q.Limit, &q.Offset
	err := decodeArgs(raw, extra)
	return q, err
}

// arguments maps argument names to *string, *int, or **bool destinations.
type arguments map[string]any

// decodeArgs fills the destinations. It rejects unknown, null, empty, and wrongly typed
// values. Absent arguments keep the value of their destination.
func decodeArgs(raw json.RawMessage, dst arguments) error {
	allowed := map[string]bool{}
	for name := range dst {
		allowed[name] = true
	}
	args, err := parseStrictArgs(raw, allowed)
	if err != nil {
		return &portal.ValidationError{Message: err.Error()}
	}
	for name, v := range args {
		switch p := dst[name].(type) {
		case *string:
			*p, err = decodeString(v, name)
			if err == nil && (safe.HasInvalidInput(*p) || safe.IsEffectivelyEmpty(*p)) {
				err = fmt.Errorf("argument %q must be visible text without control or BiDi characters", name)
			}
		case **bool:
			text := string(trimJSONWhitespace(v))
			if text != "true" && text != "false" {
				err = fmt.Errorf("argument %q must be a boolean", name)
				break
			}
			b := text == "true"
			*p = &b
		case *int:
			lo, hi := integerRange(name)
			*p, err = decodeIntegral(v, name, lo, hi)
		}
		if err != nil {
			return &portal.ValidationError{Message: err.Error()}
		}
	}
	return nil
}

func integerRange(name string) (lo, hi int) {
	switch name {
	case "limit":
		return 1, portal.MaxLimit
	case "offset":
		return 0, portal.MaxOffset
	case "level":
		return 1, rpt.MaxLevel
	}
	return portal.MinYear, portal.MaxYear
}

func parseCancelledNotificationParams(raw json.RawMessage) (string, bool) {
	trimmed := trimJSONWhitespace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return "", false
	}
	fields, err := parseObjectNoDuplicateKeys(trimmed)
	if err != nil {
		return "", false
	}
	var reqIDRaw json.RawMessage
	var hasReqID bool
	for k, v := range fields {
		switch k {
		case "requestId":
			reqIDRaw = v
			hasReqID = true
		case "reason":
			if _, err := decodeString(v, "reason"); err != nil {
				return "", false
			}
		case "_meta":
			if err := validateMetaObject(v); err != nil {
				return "", false
			}
		default:
			return "", false
		}
	}
	if !hasReqID {
		return "", false
	}
	return canonicalRequestID(reqIDRaw)
}
