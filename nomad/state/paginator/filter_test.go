// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package paginator

import (
	"errors"
	"testing"
	"time"

	"github.com/hashicorp/go-bexpr"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/state"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/stretchr/testify/require"
)

func TestGenericFilter(t *testing.T) {
	ci.Parallel(t)
	ids := []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9"}

	filters := []Filter{GenericFilter{
		Allow: func(raw any) (bool, error) {
			result := raw.(*mockObject)
			return result.id > "5", nil
		},
	}}
	iter := newTestIterator(ids)
	tokenizer := testTokenizer{}
	opts := structs.QueryOptions{
		PerPage: 3,
	}
	results := []string{}
	paginator, err := NewPaginator(iter, tokenizer, filters, opts,
		func(raw any) error {
			result := raw.(*mockObject)
			results = append(results, result.id)
			return nil
		},
	)
	require.NoError(t, err)

	nextToken, err := paginator.Page()
	require.NoError(t, err)

	expected := []string{"6", "7", "8"}
	require.Equal(t, "9", nextToken)
	require.Equal(t, expected, results)
}

func TestNamespaceFilter(t *testing.T) {
	ci.Parallel(t)

	mocks := []*mockObject{
		{namespace: "default"},
		{namespace: "dev"},
		{namespace: "qa"},
		{namespace: "region-1"},
	}

	cases := []struct {
		name      string
		allowable map[string]bool
		expected  []string
	}{
		{
			name:     "nil map",
			expected: []string{"default", "dev", "qa", "region-1"},
		},
		{
			name:      "allow default",
			allowable: map[string]bool{"default": true},
			expected:  []string{"default"},
		},
		{
			name:      "allow multiple",
			allowable: map[string]bool{"default": true, "dev": false, "qa": true},
			expected:  []string{"default", "qa"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			filters := []Filter{NamespaceFilter{
				AllowableNamespaces: tc.allowable,
			}}
			iter := newTestIteratorWithMocks(mocks)
			tokenizer := testTokenizer{}
			opts := structs.QueryOptions{
				PerPage: int32(len(mocks)),
			}

			results := []string{}
			paginator, err := NewPaginator(iter, tokenizer, filters, opts,
				func(raw any) error {
					result := raw.(*mockObject)
					results = append(results, result.namespace)
					return nil
				},
			)
			require.NoError(t, err)

			nextToken, err := paginator.Page()
			require.NoError(t, err)
			require.Equal(t, "", nextToken)
			require.Equal(t, tc.expected, results)
		})
	}
}

func BenchmarkEvalListFilter(b *testing.B) {
	const evalCount = 100_000

	b.Run("filter with index", func(b *testing.B) {
		state := setupPopulatedState(b, evalCount)
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			iter, _ := state.EvalsByNamespace(nil, structs.DefaultNamespace)
			var lastSeen string
			var countSeen int
			for {
				raw := iter.Next()
				if raw == nil {
					break
				}
				eval := raw.(*structs.Evaluation)
				lastSeen = eval.ID
				countSeen++
			}
			if countSeen < evalCount/2 {
				b.Fatalf("failed: %d evals seen, lastSeen=%s", countSeen, lastSeen)
			}
		}
	})

	b.Run("filter with go-bexpr", func(b *testing.B) {
		state := setupPopulatedState(b, evalCount)
		evaluator, err := bexpr.CreateEvaluator(`Namespace == "default"`)
		if err != nil {
			b.Fatalf("failed: %v", err)
		}
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			iter, _ := state.Evals(nil, false)
			var lastSeen string
			var countSeen int
			for {
				raw := iter.Next()
				if raw == nil {
					break
				}
				match, err := evaluator.Evaluate(raw)
				if !match || err != nil {
					continue
				}
				eval := raw.(*structs.Evaluation)
				lastSeen = eval.ID
				countSeen++
			}
			if countSeen < evalCount/2 {
				b.Fatalf("failed: %d evals seen, lastSeen=%s", countSeen, lastSeen)
			}
		}
	})

	b.Run("paginated filter with index", func(b *testing.B) {
		state := setupPopulatedState(b, evalCount)
		opts := structs.QueryOptions{
			PerPage: 100,
		}
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			iter, _ := state.EvalsByNamespace(nil, structs.DefaultNamespace)
			tokenizer := NewStructsTokenizer(iter, StructsTokenizerOptions{WithID: true})

			var evals []*structs.Evaluation
			paginator, err := NewPaginator(iter, tokenizer, nil, opts, func(raw any) error {
				eval := raw.(*structs.Evaluation)
				evals = append(evals, eval)
				return nil
			})
			if err != nil {
				b.Fatalf("failed: %v", err)
			}
			paginator.Page()
		}
	})

	b.Run("paginated filter with go-bexpr", func(b *testing.B) {
		state := setupPopulatedState(b, evalCount)
		opts := structs.QueryOptions{
			PerPage: 100,
			Filter:  `Namespace == "default"`,
		}
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			iter, _ := state.Evals(nil, false)
			tokenizer := NewStructsTokenizer(iter, StructsTokenizerOptions{WithID: true})

			var evals []*structs.Evaluation
			paginator, err := NewPaginator(iter, tokenizer, nil, opts, func(raw any) error {
				eval := raw.(*structs.Evaluation)
				evals = append(evals, eval)
				return nil
			})
			if err != nil {
				b.Fatalf("failed: %v", err)
			}
			paginator.Page()
		}
	})

	b.Run("paginated filter with index last page", func(b *testing.B) {
		state := setupPopulatedState(b, evalCount)

		// Find the last eval ID.
		iter, _ := state.Evals(nil, false)
		var lastSeen string
		for {
			raw := iter.Next()
			if raw == nil {
				break
			}
			eval := raw.(*structs.Evaluation)
			lastSeen = eval.ID
		}

		opts := structs.QueryOptions{
			PerPage:   100,
			NextToken: lastSeen,
		}
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			iter, _ := state.EvalsByNamespace(nil, structs.DefaultNamespace)
			tokenizer := NewStructsTokenizer(iter, StructsTokenizerOptions{WithID: true})

			var evals []*structs.Evaluation
			paginator, err := NewPaginator(iter, tokenizer, nil, opts, func(raw any) error {
				eval := raw.(*structs.Evaluation)
				evals = append(evals, eval)
				return nil
			})
			if err != nil {
				b.Fatalf("failed: %v", err)
			}
			paginator.Page()
		}
	})

	b.Run("paginated filter with go-bexpr last page", func(b *testing.B) {
		state := setupPopulatedState(b, evalCount)

		// Find the last eval ID.
		iter, _ := state.Evals(nil, false)
		var lastSeen string
		for {
			raw := iter.Next()
			if raw == nil {
				break
			}
			eval := raw.(*structs.Evaluation)
			lastSeen = eval.ID
		}

		opts := structs.QueryOptions{
			PerPage:   100,
			NextToken: lastSeen,
			Filter:    `Namespace == "default"`,
		}
		b.ResetTimer()

		for i := 0; i < b.N; i++ {
			iter, _ := state.Evals(nil, false)
			tokenizer := NewStructsTokenizer(iter, StructsTokenizerOptions{WithID: true})

			var evals []*structs.Evaluation
			paginator, err := NewPaginator(iter, tokenizer, nil, opts, func(raw any) error {
				eval := raw.(*structs.Evaluation)
				evals = append(evals, eval)
				return nil
			})
			if err != nil {
				b.Fatalf("failed: %v", err)
			}
			paginator.Page()
		}
	})
}

// -----------------
// BENCHMARK HELPER FUNCTIONS

func setupPopulatedState(b *testing.B, evalCount int) *state.StateStore {
	evals := generateEvals(evalCount)

	index := uint64(0)
	var err error
	state := state.TestStateStore(b)
	for _, eval := range evals {
		index++
		err = state.UpsertEvals(
			structs.MsgTypeTestSetup, index, []*structs.Evaluation{eval})
	}
	if err != nil {
		b.Fatalf("failed: %v", err)
	}
	return state
}

func generateEvals(count int) []*structs.Evaluation {
	evals := []*structs.Evaluation{}
	ns := structs.DefaultNamespace
	for i := range count {
		if i > count/2 {
			ns = "other"
		}
		evals = append(evals, generateEval(i, ns))
	}
	return evals
}

func generateEval(i int, ns string) *structs.Evaluation {
	now := time.Now().UTC().UnixNano()
	return &structs.Evaluation{
		ID:         uuid.Generate(),
		Namespace:  ns,
		Priority:   50,
		Type:       structs.JobTypeService,
		JobID:      uuid.Generate(),
		Status:     structs.EvalStatusPending,
		CreateTime: now,
		ModifyTime: now,
	}
}

// BenchmarkNodeJobListFilter measures the per-row cost of an expression over
// the larger listed types.
func BenchmarkNodeJobListFilter(b *testing.B) {
	const count = 1_000

	var nodes, jobs []any
	for range count {
		nodes = append(nodes, mock.Node())
		jobs = append(jobs, mock.Job())
	}

	cases := []struct {
		name   string
		rows   []any
		filter string
	}{
		{"node", nodes, `Attributes["kernel.name"] == "linux"`},
		{"job", jobs, `any TaskGroups as g { any g.Tasks as t { t.Driver == "exec" } }`},
	}

	for _, bc := range cases {
		b.Run(bc.name, func(b *testing.B) {
			opts := structs.QueryOptions{Filter: bc.filter}
			for b.Loop() {
				iter := &sliceIterator{rows: bc.rows}
				tokenizer := NewStructsTokenizer(iter, StructsTokenizerOptions{WithID: true})
				seen := 0
				p, err := NewPaginator(iter, tokenizer, nil, opts, func(any) error {
					seen++
					return nil
				})
				if err != nil {
					b.Fatalf("failed: %v", err)
				}
				if _, err := p.Page(); err != nil || seen != count {
					b.Fatalf("failed: seen=%d err=%v", seen, err)
				}
			}
		})
	}
}

type sliceIterator struct {
	rows []any
}

func (s *sliceIterator) Next() any {
	if len(s.rows) == 0 {
		return nil
	}
	raw := s.rows[0]
	s.rows = s.rows[1:]
	return raw
}

type viewObject struct {
	ID       string
	Secret   string `filter:"-" filter_list:"-"`
	Internal string `filter_list:"-"`
}

func TestNewPaginator_FilterViews(t *testing.T) {
	ci.Parallel(t)

	rows := []any{
		&viewObject{ID: "a", Secret: "s", Internal: "i"},
		&viewObject{ID: "b", Secret: "s", Internal: "i"},
	}
	readsA := WithFullRead(func(raw any) bool { return raw.(*viewObject).ID == "a" })
	readsAll := WithFullRead(func(any) bool { return true })
	// The view renames rows for the expression only.
	renamed := WithFilterView(func(raw any) (any, error) {
		view := *raw.(*viewObject)
		view.ID = "view-" + view.ID
		return &view, nil
	})

	cases := []struct {
		name    string
		filter  string
		options []Option
		want    []string
		hidden  bool
		wantErr string
	}{
		{name: "default hides list-only fields", filter: `Internal == "i"`, hidden: true},
		{name: "default hides secrets", filter: `Secret == "s"`, hidden: true},
		{name: "full read shows list-only fields", filter: `Internal == "i"`,
			options: []Option{readsAll}, want: []string{"a", "b"}},
		{name: "full read hides secrets", filter: `Secret == "s"`,
			options: []Option{readsAll}, hidden: true},
		{name: "view is chosen per row", filter: `ID == "a" and Internal == "i"`,
			options: []Option{readsA}, want: []string{"a"}},
		{name: "unreadable row refuses", filter: `Internal == "i"`,
			options: []Option{readsA}, hidden: true},
		{name: "filter view", filter: `ID == "view-b"`,
			options: []Option{renamed}, want: []string{"b"}},
		{name: "filter view error", filter: `ID == "a"`,
			options: []Option{WithFilterView(func(any) (any, error) { return nil, errors.New("lookup failed") })},
			wantErr: "lookup failed"},
		{name: "options are unused without a filter",
			options: []Option{renamed, readsA}, want: []string{"a", "b"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			iter := &sliceIterator{rows: rows}
			var got []string
			p, err := NewPaginator(iter, viewTokenizer{}, nil,
				structs.QueryOptions{Filter: tc.filter},
				func(raw any) error {
					got = append(got, raw.(*viewObject).ID)
					return nil
				}, tc.options...)
			require.NoError(t, err)

			_, err = p.Page()
			switch {
			case tc.hidden:
				require.Error(t, err)
				require.True(t, IsHiddenFieldError(err), err.Error())
			case tc.wantErr != "":
				require.ErrorContains(t, err, tc.wantErr)
				require.False(t, IsHiddenFieldError(err))
			default:
				require.NoError(t, err)
				require.Equal(t, tc.want, got)
			}
		})
	}
}

type viewTokenizer struct{}

func (viewTokenizer) GetToken(raw any) string { return raw.(*viewObject).ID }

func TestNewFullReadEvaluator(t *testing.T) {
	ci.Parallel(t)

	row := &viewObject{Secret: "s", Internal: "i"}

	evaluator, err := NewFullReadEvaluator(`Internal == "i"`)
	require.NoError(t, err)
	match, err := evaluator.Evaluate(row)
	require.NoError(t, err)
	require.True(t, match)

	evaluator, err = NewFullReadEvaluator(`Secret == "s"`)
	require.NoError(t, err)
	_, err = evaluator.Evaluate(row)
	require.True(t, IsHiddenFieldError(err))

	_, err = NewFullReadEvaluator(`Internal ==`)
	require.Error(t, err)
	require.False(t, IsHiddenFieldError(nil))
}
