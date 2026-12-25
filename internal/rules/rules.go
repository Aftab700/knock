package rules

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"reflect"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/builtin"
	"github.com/expr-lang/expr/vm"
)

type Context struct {
	Budget   *evaluationBudget `expr:"__budget"`
	Protocol string            `expr:"protocol"`
	Kind     string            `expr:"kind"`
	Zone     string            `expr:"zone"`
	Host     string            `expr:"host"`
	Req      HTTP              `expr:"req"`
	DNS      DNS               `expr:"dns"`
	SMTP     SMTP              `expr:"smtp"`
}

type HTTPContext struct {
	Budget   *evaluationBudget `expr:"__budget"`
	Protocol string            `expr:"protocol"`
	Kind     string            `expr:"kind"`
	Zone     string            `expr:"zone"`
	Host     string            `expr:"host"`
	Req      HTTP              `expr:"req"`
}

type DNSContext struct {
	Budget   *evaluationBudget `expr:"__budget"`
	Protocol string            `expr:"protocol"`
	Kind     string            `expr:"kind"`
	Zone     string            `expr:"zone"`
	Host     string            `expr:"host"`
	DNS      DNS               `expr:"dns"`
}

type SMTPContext struct {
	Budget   *evaluationBudget `expr:"__budget"`
	Protocol string            `expr:"protocol"`
	Kind     string            `expr:"kind"`
	Zone     string            `expr:"zone"`
	Host     string            `expr:"host"`
	SMTP     SMTP              `expr:"smtp"`
}

type HTTP struct {
	Method            string
	Path              string
	Host              string
	HostHeader        string
	Proto             string
	Headers           map[string][]string
	Trailers          map[string][]string
	RawRequestLine    []byte
	RawHeaders        []byte
	RawTrailers       []byte
	Malformed         bool
	HeadersTruncated  bool
	TrailersTruncated bool
	Body              string
	BodyError         string
	Truncated         bool
	Remote            string
}

type DNS struct {
	Name          string
	Type          string
	Class         string
	Raw           []byte
	ParseError    string
	QuestionCount int
	Opcode        int
	Remote        string
}

type SMTP struct {
	Command            string
	Argument           string
	From               string
	To                 []string
	MailCommand        string
	RcptCommands       []string
	DataCommand        string
	Port               int
	Headers            map[string][]string
	Raw                []byte
	HeaderError        string
	ReadError          string
	Truncated          bool
	EnvelopeTruncated  bool
	RecipientCount     int
	RecipientTruncated bool
	Username           string
	Password           string
	Token              string
	Remote             string
}

func Compile(source string) (*vm.Program, error) {
	return compile(source, Context{})
}

func compile(source string, environment any) (*vm.Program, error) {
	if len(source) == 0 || len(source) > 8192 {
		return nil, fmt.Errorf("expression must be 1–8192 bytes")
	}
	// Prevent constant folding from constructing large values during compile.
	guard := new(budgetPatcher)
	options := []expr.Option{expr.Env(environment), expr.AsBool(), expr.MaxNodes(512), expr.Optimize(false), expr.Patch(guard)}
	for _, name := range disabledFunctions {
		options = append(options, expr.DisableBuiltin(name))
	}
	program, err := expr.Compile(source, options...)
	if guard.err != nil {
		return nil, guard.err
	}
	return program, err
}

// These builtins can allocate large output before Expr accounts for it.
var disabledFunctions = []string{"repeat", "replace", "join", "reduce", "toJSON", "string", "concat", "flatten"}

type evaluationBudget struct {
	steps       int
	stringBytes int
}

func (b *evaluationBudget) Step() bool {
	b.steps++
	if b.steps > 4096 {
		panic("rule iteration budget exceeded") // Expr converts VM panics to errors.
	}
	return true
}

func (b *evaluationBudget) Concat(left, right string) string {
	if len(left)+len(right) > 128<<10 {
		panic("rule string size limit exceeded")
	}
	b.accountString(len(left) + len(right))
	return left + right
}

func (b *evaluationBudget) String(value string) string {
	b.accountString(len(value))
	return value
}

func (b *evaluationBudget) accountString(size int) {
	if size > (4<<20)-b.stringBytes {
		panic("rule string output budget exceeded")
	}
	b.stringBytes += size
}

type budgetPatcher struct {
	err    error
	depths map[*ast.PredicateNode]int
}

type predicateDepth struct {
	depths map[*ast.PredicateNode]int
	max    int
}

func (d *predicateDepth) Visit(node *ast.Node) {
	if n, ok := (*node).(*ast.PredicateNode); ok {
		d.max = max(d.max, d.depths[n])
	}
}

func budgetCall(method string, args ...ast.Node) *ast.CallNode {
	return &ast.CallNode{Callee: &ast.MemberNode{Node: &ast.IdentifierNode{Value: "__budget"}, Property: &ast.StringNode{Value: method}, Method: true}, Arguments: args}
}

func (p *budgetPatcher) Visit(node *ast.Node) {
	switch n := (*node).(type) {
	case *ast.PredicateNode:
		if p.depths == nil {
			p.depths = make(map[*ast.PredicateNode]int)
		}
		nested := predicateDepth{depths: p.depths}
		ast.Walk(&n.Node, &nested)
		p.depths[n] = nested.max + 1
		if nested.max >= 4 {
			p.err = fmt.Errorf("rule predicates may nest at most four levels")
			return
		}
		// Both branches preserve the predicate's original result type. The
		// counter runs before each iteration, including nested predicates.
		n.Node = &ast.ConditionalNode{Cond: budgetCall("Step"), Exp1: n.Node, Exp2: n.Node}
	case *ast.BinaryNode:
		if n.Operator == "+" && n.Type() != nil {
			switch n.Type().Kind() {
			case reflect.String:
				ast.Patch(node, budgetCall("Concat", n.Left, n.Right))
			case reflect.Interface:
				p.err = fmt.Errorf("addition requires statically typed operands")
			}
		}
	case *ast.CallNode, *ast.BuiltinNode:
		if (*node).Type() != nil && (*node).Type().Kind() == reflect.String {
			ast.Patch(node, budgetCall("String", *node))
		}
	}
}

func CompileFor(protocol, source string) (*vm.Program, error) {
	switch protocol {
	case "http":
		return compile(source, HTTPContext{})
	case "dns":
		return compile(source, DNSContext{})
	case "smtp":
		return compile(source, SMTPContext{})
	default:
		return nil, fmt.Errorf("unsupported rule protocol %q", protocol)
	}
}

func Match(program *vm.Program, event Context) (bool, error) {
	return run(program, event)
}

func MatchFor(program *vm.Program, protocol string, event Context) (bool, error) {
	switch protocol {
	case "http":
		return run(program, HTTPContext{Protocol: event.Protocol, Kind: event.Kind, Zone: event.Zone, Host: event.Host, Req: event.Req})
	case "dns":
		return run(program, DNSContext{Protocol: event.Protocol, Kind: event.Kind, Zone: event.Zone, Host: event.Host, DNS: event.DNS})
	case "smtp":
		return run(program, SMTPContext{Protocol: event.Protocol, Kind: event.Kind, Zone: event.Zone, Host: event.Host, SMTP: event.SMTP})
	default:
		return false, fmt.Errorf("unsupported rule protocol %q", protocol)
	}
}

func run(program *vm.Program, event any) (bool, error) {
	if program == nil {
		return false, fmt.Errorf("rule program is nil")
	}
	budget := new(evaluationBudget)
	switch value := event.(type) {
	case Context:
		value.Budget = budget
		event = value
	case HTTPContext:
		value.Budget = budget
		event = value
	case DNSContext:
		value.Budget = budget
		event = value
	case SMTPContext:
		value.Budget = budget
		event = value
	}
	// Expr keeps evaluation variables in a fresh VM for each Run call.
	machine := vm.VM{MemoryBudget: 32 * 1024}
	value, err := machine.Run(program, event)
	if err != nil {
		return false, err
	}
	matched, ok := value.(bool)
	if !ok {
		return false, fmt.Errorf("rule result has type %T, want bool", value)
	}
	return matched, nil
}

type Field struct {
	Name string   `json:"name"`
	Type string   `json:"type"`
	Enum []string `json:"enum,omitempty"`
}

type Schema struct {
	Variables []Field            `json:"variables"`
	Fields    map[string][]Field `json:"fields"`
	Functions []string           `json:"functions"`
	Operators []string           `json:"operators"`
}

func SchemaHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	protocol := r.URL.Query().Get("protocol")
	if protocol != "" && protocol != "http" && protocol != "dns" && protocol != "smtp" {
		http.Error(w, "invalid protocol", http.StatusBadRequest)
		return
	}
	protocols := []string{"dns", "http", "smtp"}
	if protocol != "" {
		protocols = []string{protocol}
	}
	schema := Schema{
		Variables: []Field{{Name: "protocol", Type: "string", Enum: protocols}, {Name: "kind", Type: "string"}, {Name: "zone", Type: "string"}, {Name: "host", Type: "string"}},
		Fields: map[string][]Field{
			"req":  {{Name: "Method", Type: "string", Enum: []string{"GET", "POST", "PUT", "DELETE", "PATCH", "HEAD", "OPTIONS"}}, {Name: "Path", Type: "string"}, {Name: "Host", Type: "string"}, {Name: "HostHeader", Type: "string"}, {Name: "Proto", Type: "string"}, {Name: "Headers", Type: "map[string][]string"}, {Name: "Trailers", Type: "map[string][]string"}, {Name: "RawRequestLine", Type: "[]byte"}, {Name: "RawHeaders", Type: "[]byte"}, {Name: "RawTrailers", Type: "[]byte"}, {Name: "Malformed", Type: "bool"}, {Name: "HeadersTruncated", Type: "bool"}, {Name: "TrailersTruncated", Type: "bool"}, {Name: "Body", Type: "string"}, {Name: "BodyError", Type: "string"}, {Name: "Truncated", Type: "bool"}, {Name: "Remote", Type: "string"}},
			"dns":  {{Name: "Name", Type: "string"}, {Name: "Type", Type: "string", Enum: []string{"A", "AAAA", "TXT", "MX", "NS", "CNAME", "ANY"}}, {Name: "Class", Type: "string"}, {Name: "Raw", Type: "[]byte"}, {Name: "ParseError", Type: "string"}, {Name: "QuestionCount", Type: "int"}, {Name: "Opcode", Type: "int"}, {Name: "Remote", Type: "string"}},
			"smtp": {{Name: "Command", Type: "string"}, {Name: "Argument", Type: "string"}, {Name: "From", Type: "string"}, {Name: "To", Type: "[]string"}, {Name: "MailCommand", Type: "string"}, {Name: "RcptCommands", Type: "[]string"}, {Name: "DataCommand", Type: "string"}, {Name: "Port", Type: "int"}, {Name: "Headers", Type: "map[string][]string"}, {Name: "Raw", Type: "[]byte"}, {Name: "HeaderError", Type: "string"}, {Name: "ReadError", Type: "string"}, {Name: "Truncated", Type: "bool"}, {Name: "EnvelopeTruncated", Type: "bool"}, {Name: "RecipientCount", Type: "int"}, {Name: "RecipientTruncated", Type: "bool"}, {Name: "Username", Type: "string"}, {Name: "Password", Type: "string"}, {Name: "Token", Type: "string"}, {Name: "Remote", Type: "string"}},
		},
		Functions: availableFunctions(),
		Operators: []string{"==", "!=", "<", "<=", ">", ">=", "&&", "||", "and", "or", "!", "not", "in", "matches", "contains", "startsWith", "endsWith", "+", "-", "*", "/", "%"},
	}
	if protocol != "" {
		fieldName := protocol
		if protocol == "http" {
			fieldName = "req"
		}
		schema.Fields = map[string][]Field{fieldName: schema.Fields[fieldName]}
		kinds := map[string][]string{
			"http": {"request"},
			"dns":  {"query", "invalid"},
			"smtp": {"message", "command", "auth", "auth_step"},
		}
		for i := range schema.Variables {
			switch schema.Variables[i].Name {
			case "protocol":
				schema.Variables[i].Enum = []string{protocol}
			case "kind":
				schema.Variables[i].Enum = kinds[protocol]
			}
		}
	}
	if err := json.NewEncoder(w).Encode(schema); err != nil {
		log.Printf("write rule schema: %v", err)
	}
}

func availableFunctions() []string {
	names := make([]string, 0, len(builtin.Names))
	for _, name := range builtin.Names {
		disabled := false
		for _, blocked := range disabledFunctions {
			disabled = disabled || name == blocked
		}
		if !disabled {
			names = append(names, name)
		}
	}
	return names
}
