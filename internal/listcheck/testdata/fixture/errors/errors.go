// Package errors loses read errors in the ways that the check must report, and
// handles them in the ways that it must accept.
package errors

import (
	"errors"
	"fmt"
	"log"
	"strconv"

	"fixture/sdk"
)

type service struct {
	client sdk.Client
	items  []sdk.Item
	errs   []error
}

func (*service) CountUnread(resourceType string) {}

func (s *service) ignored() {
	item, _ := s.client.Get("a") // want error
	s.client.Ping()              // want error
	_ = s.client.Ping()          // want error
	s.items = append(s.items, item)
}

func (s *service) keptOnSuccess(ids []string) {
	for _, id := range ids {
		item, err := s.client.Get(id) // want error
		if err == nil {
			s.items = append(s.items, item)
		}
	}
}

func (s *service) loggedOnly() error {
	item, err := s.client.Get("a") // want error
	if err != nil {
		log.Println(err)
		return nil
	}
	s.items = append(s.items, item)
	return nil
}

func (s *service) replaced() error {
	_, err := s.client.Get("a") // want error
	_, err = s.client.Get("b")
	return err
}

func (s *service) lastRoundOnly(ids []string) error {
	var err error
	for _, id := range ids {
		_, err = s.client.Get(id) // want error
	}
	return err
}

func (s *service) laterPage() error {
	for page := 0; ; page++ {
		item, err := s.client.Get(strconv.Itoa(page)) // want error
		if refused(err) {
			return nil
		}
		if err != nil {
			return err
		}
		s.items = append(s.items, item)
	}
}

func (s *service) throughHelper() bool {
	return s.load("a") == nil
}

func (s *service) load(id string) error {
	_, err := s.client.Get(id)
	return err
}

func (s *service) ownFunctionsRead() {
	_ = s.load("a") // want error
}

// Its caller counts as handing the error on, so the decision is made here.
func skipRefusal(err error) error { // want error
	if refused(err) {
		return nil
	}
	return err
}

func (s *service) helperDecides() error { return skipRefusal(s.client.Ping()) }

func refused(err error) bool {
	_, denied := errors.AsType[sdk.Denied](err)
	return denied
}

func notFound(err error) bool {
	_, missing := errors.AsType[sdk.Missing](err)
	return missing
}

// A missing object leaves nothing out, but a refusal does.
func (s *service) missing() error {
	_, err := s.client.Get("a")
	if notFound(err) {
		return nil
	}
	return err
}

func (s *service) missingOrRefused() error {
	_, err := s.client.Get("a") // want error
	if notFound(err) || refused(err) {
		return nil
	}
	return err
}

func (s *service) reported() error {
	_, err := s.client.Get("a")
	if refused(err) {
		s.CountUnread("fixture_item")
		return nil
	}
	return err
}

func (s *service) reportedByCondition() error {
	if err := s.client.Ping(); err != nil {
		if skipped(err) {
			return nil
		}
		return err
	}
	return nil
}

func skipped(err error) bool {
	if refused(err) {
		log.Print("skipping the items")
		return true
	}
	return false
}

func (s *service) handedOn() (err error) {
	defer func() { err = errors.Join(err, s.client.Ping()) }()
	if err = s.client.Ping(); err != nil {
		return
	}
	switch _, failure := s.client.Get("a"); {
	case failure != nil:
		return fmt.Errorf("get a: %w", failure)
	}
	s.errs = append(s.errs, s.client.Ping())
	if err := s.client.Ping(); err != nil {
		return sdk.Denied{}
	}
	return nil
}

// Parsing is not a read.
func parsed(value string) int {
	number, _ := strconv.Atoi(value)
	return number
}

func exemptions(c sdk.Client) {
	//listcheck:allow error only warms a cache
	_ = c.Ping()
	//listcheck:allow error // want reason
	_ = c.Ping() // want error
	//listcheck:allow error the call below was fixed // want unused
	_ = parsed("1")
}
