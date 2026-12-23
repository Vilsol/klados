package panelview

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui/model"
)

// tableOf has a row for each list of cells, which are what they are sorted by.
func tableOf(t *testing.T, head string, rows ...[]any) *Rows {
	t.Helper()
	columns, lines := []map[string]any{}, []map[string]any{}
	for i, row := range rows {
		cells := []any{}
		for c, by := range row {
			if len(columns) <= c {
				columns = append(columns, map[string]any{"id": fmt.Sprint("c", c), "label": fmt.Sprint("C", c)})
			}
			cells = append(cells, map[string]any{"t": "text", "text": fmt.Sprint(by), "sort": by})
		}
		lines = append(lines, map[string]any{"k": fmt.Sprint("u", i), "cells": cells})
	}
	a, _ := json.Marshal(columns)
	b, _ := json.Marshal(lines)
	return decodeTable(t, `{"t":"table","k":"0",`+head+`"columns":`+string(a)+`,"rows":`+string(b)+`}`)
}

func decodeTable(t *testing.T, block string) *Rows {
	t.Helper()
	m, err := Decode([]byte(`{"blocks":[` + block + `]}`))
	testza.AssertNoError(t, err)
	return NewRows(m.Blocks[0].(*Block).V.(*model.BlockTable))
}

func TestRows_Order(t *testing.T) {
	r := tableOf(t, "", []any{"pod-10", 3.0}, []any{"Pod-2", nil}, []any{"pod-1", 1.0}, []any{"árbol", 3.0})
	testza.AssertEqual(t, []int{0, 1, 2, 3}, r.Order("", TableSort{}))
	testza.AssertEqual(t, []int{3, 2, 1, 0}, r.Order("", TableSort{Column: "c0"}), "words, with their numbers as numbers")
	testza.AssertEqual(t, []int{2, 0, 3, 1}, r.Order("", TableSort{Column: "c1"}), "nothing comes last, equal ones stay")
	testza.AssertEqual(t, []int{0, 3, 2, 1}, r.Order("", TableSort{Column: "c1", Desc: true}))
	testza.AssertEqual(t, []int{0, 1, 2, 3}, r.Order("", TableSort{Column: "none"}))
	mixed := tableOf(t, "", []any{"b"}, []any{2.0}, []any{true}, []any{false})
	testza.AssertEqual(t, []int{3, 2, 1, 0}, mixed.Order("", TableSort{Column: "c0"}))
}

func TestRows_Search(t *testing.T) {
	r := tableOf(t, "", []any{"web", "Running"}, []any{"web", "Pending"}, []any{"db", "Running"})
	testza.AssertEqual(t, []int{0}, r.Order(" run WEB ", TableSort{}), "every word, in any cell")
	testza.AssertLen(t, r.Order("nope", TableSort{}), 0)
	values := decodeTable(t, `{"t":"table","k":"0","columns":[{"id":"a","label":"A"}],"rows":[
		{"k":"1","cells":[{"t":"chips","items":[{"text":"one"},{"text":"two"}]}]},{"k":"2","cells":[{"t":"labels","items":[{"key":"app","value":"web"}]}]},
		{"k":"3","cells":[{"t":"text","state":"error","error":"app=web"}]},{"k":"4","cells":[5,{"t":"text","text":"second"}]}]}`)
	testza.AssertEqual(t, []int{1}, values.Order("app=web", TableSort{}))
	testza.AssertEqual(t, []int{0}, values.Order("two", TableSort{}))
	testza.AssertNil(t, values.Cell(3, 0), "a cell that is none keeps its column")
	testza.AssertNotNil(t, values.Cell(3, 1))
}

func TestRows_SortIsKeptForTheSession(t *testing.T) {
	r := tableOf(t, `"defaultSort":{"column":"c0","desc":true},`, []any{"a"})
	m := NewSession().Memory(Scope{Kind: "p", Object: "o"})
	testza.AssertEqual(t, TableSort{"c0", true}, r.SortOf(m, "0"))
	for _, want := range []TableSort{{"c0", false}, {"c0", true}, {"c0", false}} {
		r.SetSort(m, "0", "c0")
		testza.AssertEqual(t, want, r.SortOf(m, "0"))
	}
}

func TestTableState(t *testing.T) {
	r := tableOf(t, `"select":"multi",`, []any{"a"}, []any{"b"}, []any{"c"})
	s := NewTableState()
	s.Toggle(r, 1)
	s.SelectAll(r, []int{0, 1})
	testza.AssertEqual(t, []int{0, 1}, s.SelectedOf(r, []int{0, 1, 2}))
	testza.AssertEqual(t, []int{1}, s.SelectedOf(r, []int{1, 2}), "never what the search hides")
	s.SelectAll(r, []int{0, 1})
	testza.AssertLen(t, s.SelectedOf(r, []int{0, 1, 2}), 0)

	one := tableOf(t, `"select":"single",`, []any{"a"}, []any{"b"})
	s.Toggle(one, 0)
	s.Toggle(one, 1)
	testza.AssertEqual(t, []int{1}, s.SelectedOf(one, []int{0, 1}))
	s.Toggle(one, 1)
	testza.AssertLen(t, s.SelectedOf(one, []int{0, 1}), 0)
}

// Without a rowKey another row may stand at a position after an update.
func TestTableState_PositionsAreNoNames(t *testing.T) {
	at := func(name string) *Rows {
		return decodeTable(t, `{"t":"table","k":"0","select":"multi","columns":[{"id":"a","label":"A"}],"rows":[{"k":"0","cells":[{"t":"text","text":"`+name+`"}]}]}`)
	}
	s := NewTableState()
	s.Toggle(at("web"), 0)
	testza.AssertTrue(t, s.Selected(at("web"), 0))
	testza.AssertFalse(t, s.Selected(at("db"), 0))
}

func TestNames(t *testing.T) {
	list := []string{"a", "a", "a~2", "a", "x:y", strings.Repeat("z", 200)}
	testza.AssertEqual(t, []string{"a", "a~2", "a~2~2", "a~3", "x.y", strings.Repeat("z", 80) + "…"}, Names(len(list), func(i int) string { return list[i] }))
	same := Names(100_000, func(int) string { return "same" })
	seen := map[string]bool{}
	for _, n := range same {
		seen[n] = true
	}
	testza.AssertLen(t, seen, len(same))
}

func TestConditions(t *testing.T) {
	m, err := Decode([]byte(`{"blocks":[{"t":"conditions","k":"0","columns":["type","status","lastTransitionTime","observedGeneration","message"],"rows":[
		{"type":"Ready","status":"False","tone":"error","lastTransitionTime":"2026-12-20T10:00:00Z","observedGeneration":7},{"type":"Bad","status":"","lastTransitionTime":"soon"}]}]}`))
	testza.AssertNoError(t, err)
	r := NewRows(Conditions(m.Blocks[0].(*Block).V.(*model.BlockConditions)))
	testza.AssertEqual(t, []string{"Ready", "Bad"}, r.Names)
	testza.AssertEqual(t, "badge", r.Cell(0, 1).Type)
	testza.AssertEqual(t, "error", r.Cell(0, 1).Tone)
	testza.AssertEqual(t, "time", r.Cell(0, 2).Type)
	testza.AssertEqual(t, "text", r.Cell(1, 2).Type, "a time that is none is what it says")
	testza.AssertEqual(t, 7.0, r.Cell(0, 3).Sort)
	testza.AssertEqual(t, Empty, r.Cell(0, 4).State)
	testza.AssertEqual(t, "No conditions", r.Table.Empty)
}

func TestBeside(t *testing.T) {
	columns := []Width{{100, 400}, {60, 60}, {240, 900}, {80, 120}}
	for _, c := range []struct {
		room          float32
		beside, below []int
	}{
		{480, []int{0, 1, 2, 3}, nil},
		{479, []int{0, 1, 3}, []int{2}},
		{200, []int{0, 1}, []int{2, 3}},
		{50, []int{0}, []int{1, 2, 3}},
	} {
		beside, below := Beside(columns, c.room)
		testza.AssertEqual(t, c.beside, beside, c.room)
		testza.AssertEqual(t, c.below, below, c.room)
	}
	beside, below := Beside(nil, 100)
	testza.AssertEqual(t, 0, len(beside)+len(below))
}
