// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lexmodelsv2"
	lexv2types "github.com/aws/aws-sdk-go-v2/service/lexmodelsv2/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestLexImportIDs(t *testing.T) {
	if got, want := lexV2BotLocaleImportID("en_US", "BOT123", "DRAFT"), "en_US,BOT123,DRAFT"; got != want {
		t.Fatalf("lexV2BotLocaleImportID() = %q, want %q", got, want)
	}
	if got, want := lexV2IntentImportID("INT123", "BOT123", "DRAFT", "en_US"), "INT123:BOT123:DRAFT:en_US"; got != want {
		t.Fatalf("lexV2IntentImportID() = %q, want %q", got, want)
	}
	if got, want := lexV2SlotImportID("BOT123", "DRAFT", "INT123", "en_US", "SLOT123"), "BOT123,DRAFT,INT123,en_US,SLOT123"; got != want {
		t.Fatalf("lexV2SlotImportID() = %q, want %q", got, want)
	}
	if got, want := lexV2SlotTypeImportID("BOT123", "DRAFT", "en_US", "TYPE123"), "BOT123,DRAFT,en_US,TYPE123"; got != want {
		t.Fatalf("lexV2SlotTypeImportID() = %q, want %q", got, want)
	}
}

func TestLexPagination(t *testing.T) {
	v2Client := &fakeLexV2ListBotsClient{
		pages: []*lexmodelsv2.ListBotsOutput{
			{
				BotSummaries: []lexv2types.BotSummary{{BotId: aws.String("BOT123")}},
				NextToken:    aws.String("next"),
			},
			{
				BotSummaries: []lexv2types.BotSummary{{BotId: aws.String("BOT456")}},
			},
		},
	}
	v2Bots, err := listLexV2Bots(v2Client)
	if err != nil {
		t.Fatalf("listLexV2Bots() error = %v", err)
	}
	if len(v2Bots) != 2 || v2Client.calls != 2 {
		t.Fatalf("listLexV2Bots() len/calls = %d/%d, want 2/2", len(v2Bots), v2Client.calls)
	}
}

func TestNewLexV2Resources(t *testing.T) {
	bot, ok := newLexV2BotResource(lexv2types.BotSummary{
		BotId:     aws.String("BOT123"),
		BotName:   aws.String("support"),
		BotStatus: lexv2types.BotStatusAvailable,
	})
	assertLexResource(t, bot, ok, "BOT123", lexV2BotResourceType)

	locale, ok := newLexV2BotLocaleResource("BOT123", lexv2types.BotLocaleSummary{
		BotLocaleStatus: lexv2types.BotLocaleStatusBuilt,
		LocaleId:        aws.String("en_US"),
	})
	assertLexResource(t, locale, ok, "en_US,BOT123,DRAFT", lexV2BotLocaleResourceType)

	intent, ok := newLexV2IntentResource("BOT123", "en_US", lexv2types.IntentSummary{
		IntentId:   aws.String("INT123"),
		IntentName: aws.String("FallbackIntent"),
	})
	assertLexResource(t, intent, ok, "INT123:BOT123:DRAFT:en_US", lexV2IntentResourceType)

	slot, ok := newLexV2SlotResource("BOT123", "en_US", "INT123", lexv2types.SlotSummary{
		SlotId:   aws.String("SLOT123"),
		SlotName: aws.String("AccountType"),
	})
	assertLexResource(t, slot, ok, "BOT123,DRAFT,INT123,en_US,SLOT123", lexV2SlotResourceType)

	slotType, ok := newLexV2SlotTypeResource("BOT123", "en_US", lexv2types.SlotTypeSummary{
		SlotTypeCategory: lexv2types.SlotTypeCategoryCustom,
		SlotTypeId:       aws.String("TYPE123"),
		SlotTypeName:     aws.String("AccountType"),
	})
	assertLexResource(t, slotType, ok, "BOT123,DRAFT,en_US,TYPE123", lexV2SlotTypeResourceType)

	if _, ok := newLexV2BotResource(lexv2types.BotSummary{
		BotId:     aws.String("BOT123"),
		BotName:   aws.String("support"),
		BotStatus: lexv2types.BotStatusUpdating,
	}); ok {
		t.Fatal("updating bot should be skipped")
	}
	if _, ok := newLexV2SlotTypeResource("BOT123", "en_US", lexv2types.SlotTypeSummary{
		SlotTypeCategory: lexv2types.SlotTypeCategoryExternalGrammar,
		SlotTypeId:       aws.String("TYPE123"),
		SlotTypeName:     aws.String("GrammarType"),
	}); ok {
		t.Fatal("external grammar slot type should be skipped")
	}
}

func TestLexImportableStatuses(t *testing.T) {
	if !lexV2BotImportable(lexv2types.BotStatusInactive) || lexV2BotImportable(lexv2types.BotStatusVersioning) {
		t.Fatal("Lex v2 bot importability should allow stable bot states only")
	}
	if !lexV2BotLocaleImportable(lexv2types.BotLocaleStatusReadyExpressTesting) || lexV2BotLocaleImportable(lexv2types.BotLocaleStatusBuilding) {
		t.Fatal("Lex v2 locale importability should allow stable locale states only")
	}
}

func TestLexShouldLoadResourceHonorsTypedFilters(t *testing.T) {
	v2 := LexV2ModelsGenerator{
		AWSService: AWSService{
			Service: terraformutils.Service{
				Filter: []terraformutils.ResourceFilter{{
					ServiceName:      "lexv2models_intent",
					FieldPath:        "id",
					AcceptableValues: []string{"INT123:BOT123:DRAFT:en_US"},
				}},
			},
		},
	}
	for _, serviceName := range lexV2ResourceTypes {
		got := v2.shouldLoadLexV2Resource(serviceName)
		want := serviceName == "lexv2models_intent"
		if got != want {
			t.Fatalf("shouldLoadLexV2Resource(%q) = %t, want %t", serviceName, got, want)
		}
	}
}

func TestLexInitialCleanupHonorsTypedFilters(t *testing.T) {
	intent, ok := newLexV2IntentResource("BOT123", "en_US", lexv2types.IntentSummary{
		IntentId:   aws.String("INT123"),
		IntentName: aws.String("FallbackIntent"),
	})
	assertLexResource(t, intent, ok, "INT123:BOT123:DRAFT:en_US", lexV2IntentResourceType)
	otherIntent, ok := newLexV2IntentResource("BOT123", "en_US", lexv2types.IntentSummary{
		IntentId:   aws.String("INT456"),
		IntentName: aws.String("OrderFlowers"),
	})
	assertLexResource(t, otherIntent, ok, "INT456:BOT123:DRAFT:en_US", lexV2IntentResourceType)

	v2 := LexV2ModelsGenerator{}
	v2.Resources = []terraformutils.Resource{intent, otherIntent}
	v2.Filter = []terraformutils.ResourceFilter{{
		ServiceName:      "lexv2models_intent",
		FieldPath:        "id",
		AcceptableValues: []string{"INT123:BOT123:DRAFT:en_US"},
	}}
	v2.InitialCleanup()

	if len(v2.Resources) != 1 {
		t.Fatalf("LexV2 InitialCleanup() resources len = %d, want 1", len(v2.Resources))
	}
	if got := v2.Resources[0].InstanceState.Attributes["name"]; got != "FallbackIntent" {
		t.Fatalf("LexV2 InitialCleanup() kept resource name = %q, want FallbackIntent", got)
	}
}

func TestLexInitialCleanupPreservesPostRefreshFilters(t *testing.T) {
	intent, ok := newLexV2IntentResource("BOT123", "en_US", lexv2types.IntentSummary{
		IntentId:   aws.String("INT123"),
		IntentName: aws.String("FallbackIntent"),
	})
	assertLexResource(t, intent, ok, "INT123:BOT123:DRAFT:en_US", lexV2IntentResourceType)
	otherIntent, ok := newLexV2IntentResource("BOT123", "en_US", lexv2types.IntentSummary{
		IntentId:   aws.String("INT456"),
		IntentName: aws.String("OrderFlowers"),
	})
	assertLexResource(t, otherIntent, ok, "INT456:BOT123:DRAFT:en_US", lexV2IntentResourceType)
	slot, ok := newLexV2SlotResource("BOT123", "en_US", "INT123", lexv2types.SlotSummary{
		SlotId:   aws.String("SLOT123"),
		SlotName: aws.String("FlowerType"),
	})
	assertLexResource(t, slot, ok, "BOT123,DRAFT,INT123,en_US,SLOT123", lexV2SlotResourceType)

	v2 := LexV2ModelsGenerator{}
	v2.Resources = []terraformutils.Resource{intent, otherIntent, slot}
	v2.Filter = []terraformutils.ResourceFilter{{
		ServiceName:      "lexv2models_intent",
		FieldPath:        "tags.env",
		AcceptableValues: []string{"prod"},
	}}
	v2.InitialCleanup()

	if len(v2.Resources) != 2 {
		t.Fatalf("LexV2 InitialCleanup() resources len = %d, want 2", len(v2.Resources))
	}
	for _, resource := range v2.Resources {
		if got := resource.InstanceInfo.Type; got != lexV2IntentResourceType {
			t.Fatalf("LexV2 InitialCleanup() kept resource type = %q, want %s", got, lexV2IntentResourceType)
		}
	}
}

func TestLexResourceNameUniqueness(t *testing.T) {
	v2First := terraformutils.TfSanitize(lexV2ResourceName("intent", "BOT123", "en_US", "ab", "c"))
	v2Second := terraformutils.TfSanitize(lexV2ResourceName("intent", "BOT123", "en_US", "a", "bc"))
	if v2First == v2Second {
		t.Fatalf("lexV2ResourceName() collision after sanitize: %q", v2First)
	}
}

type fakeLexV2ListBotsClient struct {
	pages []*lexmodelsv2.ListBotsOutput
	calls int
}

func (f *fakeLexV2ListBotsClient) ListBots(context.Context, *lexmodelsv2.ListBotsInput, ...func(*lexmodelsv2.Options)) (*lexmodelsv2.ListBotsOutput, error) {
	if f.calls >= len(f.pages) {
		return &lexmodelsv2.ListBotsOutput{}, nil
	}
	page := f.pages[f.calls]
	f.calls++
	return page, nil
}

func assertLexResource(t *testing.T, resource terraformutils.Resource, ok bool, wantID, wantType string) {
	t.Helper()
	if !ok {
		t.Fatal("resource should be created")
	}
	if got := resource.InstanceState.ID; got != wantID {
		t.Fatalf("resource ID = %q, want %q", got, wantID)
	}
	if got := resource.InstanceInfo.Type; got != wantType {
		t.Fatalf("resource type = %q, want %q", got, wantType)
	}
	if resource.ResourceName == "" {
		t.Fatal("resource name should not be empty")
	}
}
