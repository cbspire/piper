package capture

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// eval calls a method of page.js in the main frame. The %s verbs of the
// expression receive the arguments as JSON.
func eval[T any](ctx context.Context, s *Session, method string, args ...any) (T, error) {
	var out T
	expr, err := s.expression(method, args)
	if err != nil {
		return out, err
	}
	raw, err := evaluate(ctx, s.target, expr)
	if err != nil {
		if cause := context.Cause(ctx); cause != nil {
			err = cause
		}
		return out, err
	}
	if len(raw) == 0 {
		return out, nil
	}
	return out, json.Unmarshal(raw, &out)
}

func (s *Session) expression(method string, args []any) (string, error) {
	list := make([]any, len(args))
	for i, a := range args {
		j, err := json.Marshal(a)
		if err != nil {
			return "", err
		}
		list[i] = string(j)
	}
	return "window[" + strconv.Quote(s.key) + "]." + fmt.Sprintf(method, list...), nil
}

func evaluate(ctx context.Context, t *chromedp.Target, expr string) ([]byte, error) {
	r, err := cdp.Call(ctx, t, runtime.Evaluate, runtime.EvaluateParams{
		Expression: expr, AwaitPromise: ref(true), ReturnByValue: ref(true),
	})
	if err != nil {
		return nil, err
	}
	if e := r.ExceptionDetails; e != nil {
		msg := e.Text
		if e.Exception != nil && e.Exception.Description != "" {
			msg = e.Exception.Description
		}
		return nil, errors.New(firstLine(msg))
	}
	return r.Result.Value, nil
}

func firstLine(s string) string {
	for i, r := range s {
		if r == '\n' {
			return s[:i]
		}
	}
	return s
}

// everywhere calls a method in the page and in the frames of other sites,
// which are separate targets. Those are best effort.
func (s *Session) everywhere(ctx context.Context, method string) error {
	expr, err := s.expression(method, nil)
	if err != nil {
		return err
	}
	s.state.Lock()
	children := append([]*chromedp.Target(nil), s.children...)
	s.state.Unlock()
	var wg sync.WaitGroup
	cctx, cancel := context.WithTimeout(ctx, closeTimeout)
	defer cancel()
	for _, c := range children {
		wg.Go(func() { evaluate(cctx, c, expr) })
	}
	_, err = eval[any](ctx, s, method)
	wg.Wait()
	return err
}
