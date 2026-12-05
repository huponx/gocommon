package auditclient

import (
	"context"
	"strings"

	auditv1 "github.com/huponx/protogen/go/audit/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Rule says that a call of one RPC is an audit event.
type Rule struct {
	Category string
	Action   string // category.snake_case_verb

	// Severity and Visibility of the event; the zero values are info and internal.
	Severity   auditv1.Severity
	Visibility auditv1.Visibility

	// Target, Workspace, Actor and Metadata read the event from the request and the response (resp is nil when the call
	// failed). All are optional. Use Field to read a field of the message by its proto name.
	Target    func(req, resp proto.Message) (typ, id string)
	Workspace func(req, resp proto.Message) string
	// Actor is for the calls that have no signed-in user (a login, a registration): the user the event is about.
	Actor    func(req, resp proto.Message) string
	Metadata func(req, resp proto.Message) map[string]any

	// SuccessOnly records the successful calls only. Without it a call refused for lack of permission is recorded as
	// denied (severity at least warn), and a call that failed for another server reason as failure; the ones refused
	// for the request itself (invalid argument, not found, already exists, precondition) are not recorded: they carry
	// no information about what changed.
	SuccessOnly bool
	// Critical sends the event through the outbox when the interceptor has one.
	Outbox bool
}

// Rules maps a full method ("/billing.v1.BillingService/VoidPayment") to its rule. A method without a rule is not
// audited.
type Rules map[string]Rule

// Interceptor audits the calls the rules name. It belongs after authentication and before the check of permissions
// (grpcserver.WithAfterAuthUnary), so that it sees the calls the check refuses.
type Interceptor struct {
	Rules   Rules
	Emitter Emitter
	// Outbox, when set, takes the events of the rules with Outbox true (or critical severity).
	Outbox *Outbox
}

// Unary is the server interceptor.
func (i Interceptor) Unary() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, h grpc.UnaryHandler) (any, error) {
		rule, ok := i.Rules[info.FullMethod]
		resp, err := h(ctx, req)
		if !ok {
			return resp, err
		}
		i.record(ctx, rule, req, resp, err)
		return resp, err
	}
}

func (i Interceptor) record(ctx context.Context, r Rule, req, resp any, err error) {
	res, sev, ok := outcome(err, r)
	if !ok {
		return
	}
	rq, _ := req.(proto.Message)
	var rs proto.Message
	if err == nil {
		rs, _ = resp.(proto.Message)
	}
	e := Event{Category: r.Category, Action: r.Action, Severity: sev, Visibility: r.Visibility, Result: res}
	if r.Target != nil {
		e.TargetType, e.TargetID = r.Target(rq, rs)
	}
	if r.Workspace != nil {
		e.WorkspaceID = r.Workspace(rq, rs)
	}
	if r.Actor != nil {
		e.ActorID = r.Actor(rq, rs)
	}
	if r.Metadata != nil {
		e.Metadata = r.Metadata(rq, rs)
	}
	if err != nil {
		if e.Metadata == nil {
			e.Metadata = map[string]any{}
		}
		e.Metadata["code"] = status.Code(err).String()
	}
	if i.Outbox != nil && (r.Outbox || sev == auditv1.Severity_SEVERITY_CRITICAL) {
		if oerr := i.Outbox.Enqueue(ctx, nil, Enrich(ctx, e)); oerr == nil {
			return
		}
		// the database that failed the outbox is probably the one that failed the call: fall through to the queue
	}
	i.Emitter.Emit(ctx, e)
}

// outcome maps the error of the call to the result of the event, and whether it is recorded.
func outcome(err error, r Rule) (auditv1.Result, auditv1.Severity, bool) {
	sev := r.Severity
	if sev == auditv1.Severity_SEVERITY_UNSPECIFIED {
		sev = auditv1.Severity_SEVERITY_INFO
	}
	if err == nil {
		return auditv1.Result_RESULT_SUCCESS, sev, true
	}
	if r.SuccessOnly {
		return 0, 0, false
	}
	switch status.Code(err) {
	case codes.PermissionDenied, codes.Unauthenticated:
		return auditv1.Result_RESULT_DENIED, max(sev, auditv1.Severity_SEVERITY_WARN), true
	case codes.Internal, codes.Unavailable, codes.DataLoss, codes.Unknown, codes.DeadlineExceeded:
		return auditv1.Result_RESULT_FAILURE, sev, true
	}
	return 0, 0, false
}

// Field reads a field of a message by its proto name; "a.b" goes into the message a. It returns "" when the message is
// nil or the field is not set, and the decimal form of a number. Repeated and map fields are not read.
func Field(m proto.Message, path string) string {
	if m == nil {
		return ""
	}
	cur := m.ProtoReflect()
	parts := strings.Split(path, ".")
	for n, name := range parts {
		fd := cur.Descriptor().Fields().ByName(protoreflect.Name(name))
		if fd == nil || fd.IsList() || fd.IsMap() {
			return ""
		}
		v := cur.Get(fd)
		if n < len(parts)-1 {
			if fd.Message() == nil || !cur.Has(fd) {
				return ""
			}
			cur = v.Message()
			continue
		}
		switch fd.Kind() {
		case protoreflect.StringKind:
			return v.String()
		case protoreflect.MessageKind, protoreflect.GroupKind, protoreflect.BytesKind:
			return ""
		default:
			return v.String()
		}
	}
	return ""
}

// read reads a path of the request or of the response: "workspace_id" and "req.workspace_id" are the request,
// "resp.workspace.id" the response.
func read(req, resp proto.Message, path string) string {
	switch {
	case strings.HasPrefix(path, "resp."):
		return Field(resp, strings.TrimPrefix(path, "resp."))
	case strings.HasPrefix(path, "req."):
		return Field(req, strings.TrimPrefix(path, "req."))
	}
	return Field(req, path)
}

// TargetOf is a Rule.Target that reads the id of the target from a field (see read for the path).
func TargetOf(typ, path string) func(req, resp proto.Message) (string, string) {
	return func(req, resp proto.Message) (string, string) { return typ, read(req, resp, path) }
}

// WorkspaceOf is a Rule.Workspace that reads the workspace id from a field.
func WorkspaceOf(path string) func(req, resp proto.Message) string {
	return func(req, resp proto.Message) string { return read(req, resp, path) }
}

// ActorOf is a Rule.Actor that reads the user from a field.
func ActorOf(path string) func(req, resp proto.Message) string {
	return func(req, resp proto.Message) string { return read(req, resp, path) }
}

// MetaOf is a Rule.Metadata made of pairs name, path: MetaOf("role", "role", "new_name", "resp.workspace.name"). Empty
// values are left out. Only ids, enums and numbers belong here, never a secret or free text.
func MetaOf(pairs ...string) func(req, resp proto.Message) map[string]any {
	return func(req, resp proto.Message) map[string]any {
		m := map[string]any{}
		for i := 0; i+1 < len(pairs); i += 2 {
			if v := read(req, resp, pairs[i+1]); v != "" {
				m[pairs[i]] = v
			}
		}
		if len(m) == 0 {
			return nil
		}
		return m
	}
}
