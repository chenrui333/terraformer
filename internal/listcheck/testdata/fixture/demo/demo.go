// Package demo lists the calls that the check must report, and those that it
// must not. A want comment names the field that is reported on its line.
package demo

import "fixture/sdk"

func firstPage(c sdk.Client) []sdk.Item {
	out, _ := c.List(&sdk.Input{}) // want NextToken
	return out.Items
}

func discarded(c sdk.Client) {
	_, _ = c.List(&sdk.Input{})         // want NextToken
	items, _, _ := c.Search()           // want HasNextPage
	links, _, _ := c.Nested(nil)        // want Links
	total, _ := c.Query(&sdk.Options{}) // want Total
	_, _, _ = items, links.Items, total.Results
}

func onlyNilCheck(c sdk.Client) bool {
	out, err := c.List(&sdk.Input{}) // want NextToken
	return err == nil && out != nil
}

func helperIgnoresIt(c sdk.Client) {
	out, _ := c.List(&sdk.Input{}) // want NextToken
	names(out)
}

func names(out *sdk.Output) []sdk.Item { return out.Items }

func perParent(c sdk.Client, options *sdk.Options) {
	for {
		options.Offset++
		page, _ := c.Query(options)
		if len(page.Results) == 0 {
			return
		}
		for range page.Results {
			children := sdk.Options{}
			found, _ := c.Query(&children) // want Total
			_ = found.Results
		}
	}
}

func losses(c sdk.Client) {
	_ = c.Pages(func(page *sdk.Page) error { // want Unreachable
		_ = page.Items
		return nil
	})
	_ = c.Pages(func(page *sdk.Page) error {
		_ = page.Unreachable
		return nil
	})
	batch, _ := c.Batch(nil) // want UnprocessedItems
	_ = batch.Items
}

func pagerWithoutLoop(p *sdk.Pager) {
	page, _ := p.NextPage() // want HasMorePages
	_ = page.Items
}

func pager(p *sdk.Pager) {
	for p.HasMorePages() {
		page, _ := p.NextPage()
		_ = page.Items
	}
}

func childPagers(p *sdk.Pager) {
	for p.HasMorePages() {
		page, _ := p.NextPage()
		for _, item := range page.Items {
			child := sdk.NewPager(item)
			first, _ := child.NextPage()               // want HasMorePages
			second, _ := sdk.NewPager(item).NextPage() // want HasMorePages
			_, _ = first.Items, second.Items
		}
	}
}

func allPages(c sdk.Client) (items []sdk.Item) {
	input := &sdk.Input{}
	for {
		out, _ := c.List(input)
		items = append(items, out.Items...)
		if out.NextToken == nil {
			return items
		}
		input.NextToken = out.NextToken
	}
}

// The helper above has every page, and a wrapper leaves the check to callers.
func callers(c sdk.Client) {
	merged := func() (*sdk.Output, error) { return c.List(nil) }
	out, _ := merged() // want NextToken
	_ = out.Items
	complete, _ := follow(c)
	_ = complete.Items
	_ = collect(c.Search())
}

func follow(c sdk.Client) (*sdk.Output, error) {
	out, err := c.List(&sdk.Input{})
	for err == nil && out.NextToken != nil {
		out, err = c.List(&sdk.Input{NextToken: out.NextToken})
	}
	return out, err
}

// Passing a token on is not reading the next one.
func onePage(c sdk.Client, token *string) (*sdk.Output, error) {
	input := &sdk.Input{NextToken: token}
	input.NextToken = token
	return c.List(input)
}

func ignoresToken(c sdk.Client) {
	out, _ := onePage(c, nil) // want NextToken
	_ = out.Items
}

func collect(items []sdk.Item, response *sdk.Response, _ error) []sdk.Item {
	if response.HasNextPage() {
		return nil
	}
	return items
}

// These requests cannot ask for a page.
func unpaged(c sdk.Client) {
	zones, _, _ := c.Zones()
	model, _, _ := c.ModelWithoutPages("id")
	_, _ = zones, model.Items
}

func exemptions(c sdk.Client) {
	//listcheck:allow NextToken the input selects one item
	one, _ := c.List(&sdk.Input{})
	other, _ := c.List(&sdk.Input{}) //listcheck:allow Unreachable wrong field // want NextToken unused
	//listcheck:allow NextToken // want reason
	bare, _ := c.List(&sdk.Input{}) // want NextToken
	//listcheck:allow NextToken the call below was fixed // want unused
	fixed := allPages(c)
	_, _, _, _ = one.Items, other.Items, bare.Items, fixed
}

func exemptionScope(c sdk.Client) {
	one, _ := c.List(nil)                    //listcheck:allow NextToken covers this line only
	two, _ := c.List(nil)                    // want NextToken
	_ = c.Pages(func(page *sdk.Page) error { // want Unreachable
		//listcheck:allow NextToken covers the next call only
		inner, _ := c.List(nil)
		//listcheck:allow Unreachable does not reach the outer call // want unused
		_ = inner.Items
		return nil
	})
	_, _ = one.Items, two.Items
}
