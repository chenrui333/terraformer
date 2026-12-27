package honeycombio

import (
	"context"
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	hnyclient "github.com/honeycombio/terraform-provider-honeycombio/client"
)

type BoardGenerator struct {
	HoneycombService
}

func (g *BoardGenerator) InitResources() error {
	// Cleanup matches the unprefixed Terraform type, not the CLI selector.
	for i := range g.Filter {
		switch g.Filter[i].ServiceName {
		case "board", "honeycombio_board", "honeycombio_flexible_board":
			g.Filter[i].ServiceName = "flexible_board"
		}
	}

	client, err := g.newClient()
	if err != nil {
		return fmt.Errorf("unable to initialize Honeycomb client: %w", err)
	}

	boards, err := client.Boards.List(context.TODO())
	if err != nil {
		return fmt.Errorf("unable to list Honeycomb boards: %w", err)
	}

	for i := range boards {
		board := &boards[i]
		importable, selected := g.checkBoard(board)
		if importable && !selected && len(g.GetArgs()["datasets"].([]string)) > 0 && !g.RequestedByID("honeycombio_flexible_board") {
			continue // --datasets leaves the board out by request.
		}
		if !importable || !selected {
			if err := g.SkipResource(importreport.ReasonUnsupported, "honeycombio_flexible_board", board.ID, "it is a classic or incomplete board, or uses a dataset that is not selected"); err != nil {
				return err
			}
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			board.ID,
			board.ID,
			"honeycombio_flexible_board",
			"honeycombio",
			[]string{`^panel\.[0-9]+\.text_panel\.0\.content$`},
		))
	}
	return nil
}

func (g *BoardGenerator) PostConvertHook() error {
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}

// The flexible-board reader accepts any board ID. Never claim a classic
// board or partially import a board whose panels cannot be reconstructed.
// selected is false if a query uses a dataset outside the discovered ones.
func (g *BoardGenerator) checkBoard(board *hnyclient.Board) (importable, selected bool) {
	selected = true
	if board.BoardType != hnyclient.BoardTypeFlexible || board.ID == "" || board.Name == "" {
		return false, false
	}
	for i := range board.Panels {
		panel := &board.Panels[i]
		switch panel.PanelType {
		case hnyclient.BoardPanelTypeQuery:
			query := panel.QueryPanel
			if query == nil || query.QueryID == "" || query.QueryAnnotationID == "" {
				return false, false
			}
			selected = selected && g.selectsDataset(boardQueryDataset(*query))
		case hnyclient.BoardPanelTypeSLO:
			if panel.SLOPanel == nil || panel.SLOPanel.SLOID == "" {
				return false, false
			}
		case hnyclient.BoardPanelTypeText:
			if panel.TextPanel == nil {
				return false, false
			}
		default:
			return false, false
		}
	}
	return true, selected
}

func boardQueryPanels(board hnyclient.Board) []hnyclient.BoardQueryPanel {
	queryPanels := make([]hnyclient.BoardQueryPanel, 0, len(board.Panels))
	for _, panel := range board.Panels {
		if panel.QueryPanel == nil {
			continue
		}
		if panel.PanelType != "" && panel.PanelType != hnyclient.BoardPanelTypeQuery {
			continue
		}
		queryPanels = append(queryPanels, *panel.QueryPanel)
	}

	return queryPanels
}

func boardQueryDataset(query hnyclient.BoardQueryPanel) string {
	if query.Dataset == "" {
		// assume an unset dataset is an environment-wide query
		return environmentWideDatasetSlug
	}

	return query.Dataset
}
