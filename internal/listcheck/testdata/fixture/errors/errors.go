// Package errors loses read errors in the ways that the check must report, and
// handles them in the ways that it must accept.
package errors

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"strconv"
	"strings"

	"fixture/sdk"
)

type service struct {
	client sdk.Client
	items  []sdk.Item
	errs   []error
}

func (*service) CountUnread(resourceType string) {}

func (*service) CountUnselected(resourceType string) {}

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

func (s *service) reportedAsUnselected() error {
	_, err := s.client.Get("a") // want error
	if refused(err) {
		s.CountUnselected("fixture_item")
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

func (s *service) shadowed(ids []string) error {
	var err error
	for _, id := range ids {
		item, err := s.client.Get(id) // want error
		if err != nil {
			break
		}
		s.items = append(s.items, item)
	}
	return err
}

// The inner error is a failure of its own.
func (s *service) replacedByInner(stop func() error) error {
	_, err := s.client.Get("a")
	if err := stop(); err != nil {
		return err
	}
	return err
}

func (s *service) unwatched() {
	go s.client.Ping()    // want error
	defer s.client.Ping() // want error
	defer s.client.Close()
}

func (s *service) closureKeepsIt() error {
	_, err := s.client.Get("b")
	if err != nil {
		return err
	}
	func() {
		_, err = s.client.Get("a") // want error
	}()
	return nil
}

func (s *service) closureHandsItOn() error {
	var err error
	func() {
		_, err = s.client.Get("a")
	}()
	return err
}

func (s *service) typeSwitch() error {
	_, err := s.client.Get("a") // want error
	switch err.(type) {
	case nil, sdk.Missing:
		return nil
	case sdk.Denied:
		return nil
	default:
		return err
	}
}

func (s *service) completeTypeSwitch() error {
	_, err := s.client.Get("a")
	switch err := err.(type) {
	case nil, sdk.Missing:
		return nil
	case sdk.Denied:
		s.CountUnread("fixture_item")
		return nil
	default:
		return err
	}
}

func (s *service) otherLoggers(ids []string) {
	for _, id := range ids {
		if _, err := s.client.Get(id); err != nil { // want error
			fmt.Println(err)
			continue
		}
		if _, err := s.client.Get(id); err != nil { // want error
			fmt.Fprintln(os.Stderr, err)
			continue
		}
		if _, err := s.client.Get(id); err != nil { // want error
			slog.Warn("skipping", "error", err)
			continue
		}
		if _, err := s.client.Get(id); refused(err) {
			slog.Warn("skipping", "id", id)
		} else if err != nil {
			s.errs = append(s.errs, err)
		}
	}
}

func (s *service) stops() {
	if err := s.client.Ping(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func (s *service) iterated() error {
	for item, err := range s.client.All() { // want error
		if err == nil {
			s.items = append(s.items, item)
		}
	}
	for item, _ := range s.client.All() { // want error
		s.items = append(s.items, item)
	}
	for item, err := range s.client.All() {
		if err != nil {
			return err
		}
		s.items = append(s.items, item)
	}
	return nil
}

func (s *service) concrete() error {
	item, failure := s.client.Fetch("a") // want error
	if failure == nil {
		s.items = append(s.items, item)
	}
	if _, failure := s.client.Fetch("b"); failure != nil {
		return failure
	}
	return nil
}

func (s *service) collected(ids []string) error {
	var errs, forgotten []error
	for _, id := range ids {
		if _, err := s.client.Get(id); err != nil {
			errs = append(errs, err)
		}
		if _, err := s.client.Get(id); err != nil { // want error
			forgotten = append(forgotten, err)
		}
	}
	return errors.Join(errs...)
}

func (s *service) firstOnly(ids []string) error {
	var first error
	for _, id := range ids {
		if _, err := s.client.Get(id); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (s *service) retried() error {
	var err error
	for range 3 {
		if err = s.client.Ping(); err == nil {
			return nil
		}
	}
	return err
}

func (s *service) retriedInVain() {
	for i := 0; i < 3; i++ {
		if err := s.client.Ping(); err == nil { // want error
			return
		}
	}
}

func (s *service) loggedByCondition() error {
	if err := s.client.Ping(); err != nil { // want error
		if logged(err) {
			return nil
		}
		return err
	}
	return nil
}

func logged(err error) bool {
	log.Print(err)
	return err != nil
}

// The text is already here, but the body of a response is not.
func decoded(text string, body io.Reader, response sdk.Response) bool {
	var item sdk.Item
	if json.NewDecoder(strings.NewReader(text)).Decode(&item) != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, body)
	_ = json.NewDecoder(response.Body).Decode(&item) // want error
	return true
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
