// Copyright 2022-2026 Princess Beef Heavy Industries / Dave Shanley
// SPDX-License-Identifier: MIT

package arazzo

import (
	"context"
	"testing"

	"github.com/pb33f/go-yaml"
	"github.com/pb33f/libopenapi/arazzo/expression"
	high "github.com/pb33f/libopenapi/datamodel/high/arazzo"
	"github.com/pb33f/libopenapi/orderedmap"
	"github.com/pb33f/testify/assert"
	"github.com/pb33f/testify/require"
)

func ordersExecutor() *captureExecutor {
	return &captureExecutor{response: &ExecutionResponse{StatusCode: 200, Body: map[string]any{
		"note": nil,
		"orders": []any{
			map[string]any{"id": "a1", "total": 10, "status": "open"},
			map[string]any{"id": "b2", "total": 25, "status": "closed"},
		},
	}}}
}

func plainValue(value any) any {
	node, ok := value.(*yaml.Node)
	if !ok || node.Kind != yaml.SequenceNode {
		return value
	}
	values := make([]any, 0, len(node.Content))
	for _, item := range node.Content {
		values = append(values, expression.NodeValue(item))
	}
	return values
}

func plainOutputs(outputs map[string]any) map[string]any {
	plain := make(map[string]any, len(outputs))
	for name, value := range outputs {
		plain[name] = plainValue(value)
	}
	return plain
}

func selectValue(t *testing.T, selector, selectorType string) (any, error) {
	t.Helper()
	outputs := orderedmap.New[string, *high.OutputValue]()
	outputs.Set("value", high.NewSelectorOutputValue(&high.Selector{
		Context:  "$response.body",
		Selector: selector,
		Type:     selectorType,
	}))
	document := &high.Arazzo{
		Arazzo: "1.1.0",
		Workflows: []*high.Workflow{{
			WorkflowId: "orders",
			Steps:      []*high.Step{{StepId: "list", OperationId: "listOrders", Outputs: outputs}},
		}},
	}
	result, err := NewEngine(document, ordersExecutor(), nil).RunWorkflow(context.Background(), "orders", nil)
	require.NoError(t, err)
	if result.Error != nil {
		return nil, result.Error
	}
	return plainValue(result.Steps[0].Outputs["value"]), nil
}

func ordersWorkflow() *high.Workflow {
	stepOutputs := orderedmap.New[string, *high.OutputValue]()
	stepOutputs.Set("body", high.NewExpressionOutputValue("$response.body"))
	outputs := orderedmap.New[string, *high.OutputValue]()
	outputs.Set("totals", high.NewSelectorOutputValue(&high.Selector{
		Context:  "$steps.list.outputs.body",
		Selector: "$.orders[*].total",
		Type:     "jsonpath",
	}))
	outputs.Set("firstStatus", high.NewSelectorOutputValue(&high.Selector{
		Context:  "$steps.list.outputs.body",
		Selector: "/orders/0/status",
		Type:     "jsonpointer",
	}))
	return &high.Workflow{
		WorkflowId: "orders",
		Steps:      []*high.Step{{StepId: "list", OperationId: "listOrders", Outputs: stepOutputs}},
		Outputs:    outputs,
	}
}

func TestSelectorOutput_Values(t *testing.T) {
	tests := []struct {
		selector     string
		selectorType string
		want         any
	}{
		{"$.orders[0].id", "jsonpath", "a1"},
		{"$.orders[*].id", "jsonpath", []any{"a1", "b2"}},
		{"$.orders[?@.status == 'open'].id", "jsonpath", []any{"a1"}},
		{"$.orders[?@.total > 100]", "jsonpath", []any{}},
		{"/orders/1/id", "jsonpointer", "b2"},
		{"$.note", "jsonpath", nil},
		{"/note", "jsonpointer", nil},
	}
	for _, test := range tests {
		t.Run(test.selector, func(t *testing.T) {
			value, err := selectValue(t, test.selector, test.selectorType)
			require.NoError(t, err)
			assert.Equal(t, test.want, value)
		})
	}
}

func TestEvaluateSelector_InvalidJSONPath(t *testing.T) {
	selector := &high.Selector{Context: "$inputs.catalog", Selector: "$[", Type: "jsonpath"}

	_, err := NewEngine(&high.Arazzo{}, nil, nil).evaluateSelector(selector, &expression.Context{Inputs: map[string]any{"catalog": "x"}})
	assert.ErrorContains(t, err, `invalid jsonpath "$["`)
}

func TestSelectorOutput_InputContexts(t *testing.T) {
	tests := []struct {
		name     string
		catalog  any
		selector string
		kind     string
		want     any
		wantErr  string
	}{
		{"string slice pointer", []string{"alpha", "beta"}, "/1", "jsonpointer", "beta", ""},
		{"string slice path", []string{"alpha", "beta"}, "$[1]", "jsonpath", "beta", ""},
		{"string map pointer", map[string]string{"name": "alpha"}, "/name", "jsonpointer", "alpha", ""},
		{"int slice pointer", []int{1, 2}, "/1", "jsonpointer", int64(2), ""},
		{"int slice path", []int{1, 2}, "$[1]", "jsonpath", int64(2), ""},
		{"node value pointer", yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!str", Value: "alpha"}}}, "/0", "jsonpointer", "alpha", ""},
		{"nil node pointer", (*yaml.Node)(nil), "/name", "jsonpointer", nil, "has no value"},
		{"nil node path", (*yaml.Node)(nil), "$.name", "jsonpath", nil, "has no value"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			outputs := orderedmap.New[string, *high.OutputValue]()
			outputs.Set("value", high.NewSelectorOutputValue(&high.Selector{Context: "$inputs.catalog", Selector: test.selector, Type: test.kind}))
			document := &high.Arazzo{Arazzo: "1.1.0", Workflows: []*high.Workflow{{WorkflowId: "catalog", Outputs: outputs}}}

			result, err := NewEngine(document, nil, nil).RunWorkflow(context.Background(), "catalog", map[string]any{"catalog": test.catalog})
			require.NoError(t, err)
			if test.wantErr != "" {
				assert.ErrorContains(t, result.Error, test.wantErr)
				return
			}
			require.NoError(t, result.Error)
			assert.Equal(t, test.want, result.Outputs["value"])
		})
	}
}

func TestSelectorOutput_Errors(t *testing.T) {
	tests := []struct {
		selector     string
		selectorType string
		wantErr      string
	}{
		{"$.note.id", "jsonpath", `jsonpath "$.note.id" matched nothing`},
		{"/note/id", "jsonpointer", `cannot traverse into scalar`},
	}
	for _, test := range tests {
		t.Run(test.selector, func(t *testing.T) {
			_, err := selectValue(t, test.selector, test.selectorType)
			assert.ErrorContains(t, err, test.wantErr)
		})
	}
}

func TestEvaluateSelector_ContextErrors(t *testing.T) {
	engine := NewEngine(&high.Arazzo{Arazzo: "1.1.0"}, nil, nil)
	exprCtx := &expression.Context{Inputs: map[string]any{"empty": nil, "unencodable": make(chan int)}}
	tests := []struct {
		context string
		wantErr string
	}{
		{"$inputs.empty", "has no value"},
		{"$response.body", "failed to evaluate selector context"},
		{"$inputs.unencodable", "failed to prepare selector context"},
	}
	for _, test := range tests {
		t.Run(test.context, func(t *testing.T) {
			_, err := engine.evaluateSelector(&high.Selector{Context: test.context, Selector: "$.id", Type: "jsonpath"}, exprCtx)
			assert.ErrorContains(t, err, test.wantErr)
		})
	}
}

func TestSelectorOutput_WorkflowOutputs(t *testing.T) {
	document := &high.Arazzo{Arazzo: "1.1.0", Workflows: []*high.Workflow{ordersWorkflow()}}

	result, err := NewEngine(document, ordersExecutor(), nil).RunWorkflow(context.Background(), "orders", nil)
	require.NoError(t, err)
	require.NoError(t, result.Error)
	assert.Equal(t, map[string]any{
		"totals":      []any{int64(10), int64(25)},
		"firstStatus": "open",
	}, plainOutputs(result.Outputs))
}

func TestSelectorOutput_AWorkflowWithSelectorOutputsCanBeCalled(t *testing.T) {
	document := &high.Arazzo{
		Arazzo: "1.1.0",
		Workflows: []*high.Workflow{
			ordersWorkflow(),
			{WorkflowId: "caller", Steps: []*high.Step{{StepId: "call", WorkflowId: "orders"}}},
		},
	}

	result, err := NewEngine(document, ordersExecutor(), nil).RunWorkflow(context.Background(), "caller", nil)
	require.NoError(t, err)
	assert.NoError(t, result.Error)
}

func TestSelectorSupported(t *testing.T) {
	tests := []struct {
		name     string
		selector *high.Selector
		want     bool
	}{
		{"jsonpath", &high.Selector{Type: "jsonpath"}, true},
		{"jsonpath rfc9535", &high.Selector{ExpressionType: &high.ExpressionType{Type: "jsonpath", Version: "rfc9535"}}, true},
		{"jsonpath draft", &high.Selector{ExpressionType: &high.ExpressionType{Type: "jsonpath", Version: "draft-goessner-dispatch-jsonpath-00"}}, false},
		{"jsonpointer", &high.Selector{Type: "jsonpointer"}, true},
		{"jsonpointer rfc6901", &high.Selector{ExpressionType: &high.ExpressionType{Type: "jsonpointer", Version: "rfc6901"}}, true},
		{"jsonpointer unknown version", &high.Selector{ExpressionType: &high.ExpressionType{Type: "jsonpointer", Version: "draft"}}, false},
		{"xpath", &high.Selector{Type: "xpath"}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, selectorSupported(test.selector))
		})
	}
}
