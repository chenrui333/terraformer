// SPDX-License-Identifier: Apache-2.0

package commercetools

import (
	"context"
	"errors"
)

type listRequest[R, P any] interface {
	Sort(expressions []string) R
	Limit(limit int) R
	WithTotal(total bool) R
	Where(predicates []string) R
	PredicateVar(variables map[string][]string) R
	Execute(ctx context.Context) (*P, error)
}

// listAll reads every page of a query, which by default returns 20 objects.
// It pages by ID: offsets are capped and the total is only an estimate.
func listAll[R listRequest[R, P], P, T any](request R, results func(*P) (objects []T, limit int), id func(T) string) ([]T, error) {
	var all []T
	var lastID string
	request = request.Sort([]string{"id asc"}).Limit(500).WithTotal(false)
	for {
		page, err := request.Execute(context.Background())
		if err != nil {
			return nil, err
		}
		objects, limit := results(page)
		for _, object := range objects {
			if id(object) <= lastID {
				return nil, errors.New("commercetools: the IDs of a list did not advance")
			}
			lastID = id(object)
		}
		all = append(all, objects...)
		if len(objects) == 0 || len(objects) < limit {
			return all, nil
		}
		request = request.Where([]string{"id > :lastId"}).PredicateVar(map[string][]string{"var.lastId": {lastID}})
	}
}
