// Package sdk has the response shapes of the real SDKs.
package sdk

import (
	"iter"
	"net/http"
)

type Item struct{ Name string }

// Input and Output are AWS operations.
type Input struct{ NextToken *string }

type Output struct {
	Items     []Item
	NextToken *string
}

type Pager struct{}

func (*Pager) HasMorePages() bool         { return false }
func (*Pager) NextPage() (*Output, error) { return nil, nil }

func NewPager(Item) *Pager { return nil }

// Page is a Google list, whose SDK follows the tokens.
type Page struct {
	Items         []Item
	NextPageToken string
	Unreachable   []string
}

type Batch struct {
	Items            []Item
	UnprocessedItems []string
}

// Response is returned by every method of an SDK, paged or not.
type Response struct {
	*http.Response
	next string
}

func (r *Response) HasNextPage() bool { return r.next != "" }

type Options struct{ Offset int }

type Counted struct {
	Results []Item
	Total   int
}

// Nested announces the next page below a container.
type Nested struct {
	Items []Item
	Links *struct{ Next string }
}

type Client struct{}

func (Client) List(*Input) (*Output, error)                                { return nil, nil }
func (Client) Pages(func(*Page) error) error                               { return nil }
func (Client) Batch([]string) (*Batch, error)                              { return nil, nil }
func (Client) Search(...*Options) ([]Item, *Response, error)               { return nil, nil, nil }
func (Client) Zones() ([]Item, *Response, error)                           { return nil, nil, nil }
func (Client) Query(*Options) (*Counted, error)                            { return nil, nil }
func (Client) Nested(*Options) (Nested, *http.Response, error)             { return Nested{}, nil, nil }
func (Client) ModelWithoutPages(id string) (Nested, *http.Response, error) { return Nested{}, nil, nil }

// Denied and Missing are errors of the service.
type Denied struct{ error }

type Missing struct{ error }

func (Client) Get(id string) (Item, error) { return Item{}, nil }
func (Client) Ping() error                 { return nil }
func (Client) Close() error                { return nil }

func (Client) All() iter.Seq2[Item, error]      { return nil }
func (Client) Fetch(id string) (Item, *Failure) { return Item{}, nil }

// Failure is a concrete error type.
type Failure struct{ Code int }

func (*Failure) Error() string { return "" }
