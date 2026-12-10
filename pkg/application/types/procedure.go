package types

// ProcedureSpec is a procedure's machine part as its frontmatter stores it.
// The engine validates it on load; Guard and When are expressions of its
// guard language, Args and Default literal values.
type ProcedureSpec struct {
	Params  map[string]ProcedureVar `yaml:"params,omitempty"`
	State   map[string]ProcedureVar `yaml:"state,omitempty"`
	Steps   []ProcedureStep         `yaml:"steps,omitempty"`
	Framing []ProcedureInject       `yaml:"framing,omitempty"`
	// ServeBudget is the declared worst-case serve total in bytes; zero
	// takes the engine's default.
	ServeBudget int `yaml:"serveBudget,omitempty"`
}

// ProcedureVar declares one param or state field. Type is a type expression
// such as text or list<attachment-handle>.
type ProcedureVar struct {
	Type     string `yaml:"type"`
	Optional bool   `yaml:"optional,omitempty"`
	Desc     string `yaml:"desc,omitempty"`
	Default  any    `yaml:"default,omitempty"`
	PatchOf  string `yaml:"patchOf,omitempty"`
}

// ProcedureStep is one node of a procedure's step graph. Collect names state
// fields, a trailing ? marking one optional.
type ProcedureStep struct {
	ID          string                `yaml:"id"`
	Collect     []string              `yaml:"collect,omitempty"`
	Inject      []ProcedureInject     `yaml:"inject,omitempty"`
	Render      string                `yaml:"render,omitempty"`
	Chooser     Chooser               `yaml:"chooser,omitempty"`
	Options     []ProcedureOption     `yaml:"options,omitempty"`
	Guard       string                `yaml:"guard,omitempty"`
	Op          string                `yaml:"op,omitempty"`
	Transitions []ProcedureTransition `yaml:"transitions,omitempty"`
	Goal        string                `yaml:"goal,omitempty"`
	ServeDelta  []string              `yaml:"serveDelta,omitempty"`
}

// Chooser names who advances a step; empty means gate.
type Chooser string

const (
	ChooserGate  Chooser = "gate"
	ChooserAgent Chooser = "agent"
	ChooserUser  Chooser = "user"
)

// ProcedureInject is a query a step or a shell's framing runs before serving.
type ProcedureInject struct {
	ID       string         `yaml:"id,omitempty"`
	Fn       string         `yaml:"fn"`
	Args     map[string]any `yaml:"args,omitempty"`
	MaxBytes int            `yaml:"maxBytes,omitempty"`
	MaxItems int            `yaml:"maxItems,omitempty"`
}

// ProcedureOption is one choice on an agent or user chooser step.
type ProcedureOption struct {
	Choice   string             `yaml:"choice"`
	Call     string             `yaml:"call,omitempty"`
	Collect  []string           `yaml:"collect,omitempty"`
	To       string             `yaml:"to"`
	Dispatch *ProcedureDispatch `yaml:"dispatch,omitempty"`
}

// ProcedureDispatch seeds a dispatched child: child field <- parent field.
type ProcedureDispatch struct {
	Procedure string            `yaml:"procedure,omitempty"`
	Seed      map[string]string `yaml:"seed,omitempty"`
}

// ProcedureTransition is one ordered transition; Otherwise marks the
// fallback.
type ProcedureTransition struct {
	When      string `yaml:"when,omitempty"`
	Otherwise string `yaml:"otherwise,omitempty"`
	To        string `yaml:"to,omitempty"`
}
