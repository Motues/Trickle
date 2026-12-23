package store

import (
	"context"
	"errors"
	"testing"
)

func TestSegmentsCRUDAndScopes(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "Site", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	other, err := st.CreateWebsite(ctx, "Other", "other.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite other: %v", err)
	}

	siteSegment, err := st.CreateSegment(ctx, SavedSegmentInput{
		WebsiteID: site.ID,
		Name:      "  Paid  ",
		Filters:   []string{"channel:eq:Paid Search", "path:contains:/pricing"},
	})
	if err != nil {
		t.Fatalf("CreateSegment site: %v", err)
	}
	if siteSegment.Name != "Paid" || siteSegment.WebsiteID == nil || *siteSegment.WebsiteID != site.ID {
		t.Fatalf("site segment = %+v", siteSegment)
	}
	global, err := st.CreateSegment(ctx, SavedSegmentInput{
		Name:    "All mobile",
		Filters: []string{"device:eq:mobile"},
	})
	if err != nil {
		t.Fatalf("CreateSegment global: %v", err)
	}
	if global.WebsiteID != nil {
		t.Fatalf("global segment website = %v, want nil", *global.WebsiteID)
	}
	if _, err := st.CreateSegment(ctx, SavedSegmentInput{WebsiteID: site.ID, Name: "paid"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate name err = %v, want ErrConflict", err)
	}

	visible, err := st.ListSegments(ctx, site.ID)
	if err != nil {
		t.Fatalf("ListSegments: %v", err)
	}
	if len(visible) != 2 {
		t.Fatalf("site sees %d segments, want 2: %+v", len(visible), visible)
	}
	otherVisible, err := st.ListSegments(ctx, other.ID)
	if err != nil {
		t.Fatalf("ListSegments other: %v", err)
	}
	if len(otherVisible) != 1 || otherVisible[0].ID != global.ID {
		t.Fatalf("other site sees %+v, want only global", otherVisible)
	}
	onlyGlobal, err := st.ListSegments(ctx, "")
	if err != nil {
		t.Fatalf("ListSegments global: %v", err)
	}
	if len(onlyGlobal) != 1 || onlyGlobal[0].ID != global.ID {
		t.Fatalf("global list = %+v", onlyGlobal)
	}

	newName := "Campaigns"
	filters := []string{"utm_campaign:eq:spring"}
	updated, err := st.UpdateSegment(ctx, siteSegment.ID, SavedSegmentUpdate{Name: &newName, Filters: &filters})
	if err != nil {
		t.Fatalf("UpdateSegment: %v", err)
	}
	if updated.Name != newName || len(updated.Filters) != 1 || updated.Filters[0] != filters[0] {
		t.Fatalf("updated = %+v", updated)
	}
	if err := st.DeleteSegment(ctx, siteSegment.ID); err != nil {
		t.Fatalf("DeleteSegment: %v", err)
	}
	if err := st.DeleteSegment(ctx, siteSegment.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing err = %v, want ErrNotFound", err)
	}
}

func TestAnnotationsCRUDAndRange(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "Site", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	other, err := st.CreateWebsite(ctx, "Other", "other.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite other: %v", err)
	}

	first, err := st.CreateAnnotation(ctx, AnnotationInput{
		WebsiteID: site.ID,
		Title:     "  v1.0 ",
		Category:  "release",
		At:        1_700_000_000,
	})
	if err != nil {
		t.Fatalf("CreateAnnotation: %v", err)
	}
	if first.Title != "v1.0" || first.Category != AnnotationRelease {
		t.Fatalf("annotation = %+v", first)
	}
	if _, err := st.CreateAnnotation(ctx, AnnotationInput{WebsiteID: site.ID, Title: "bad", Category: "nope", At: 100}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid category err = %v, want ErrInvalid", err)
	}
	if _, err := st.CreateAnnotation(ctx, AnnotationInput{WebsiteID: site.ID, Title: "no time", At: 0}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing time err = %v, want ErrInvalid", err)
	}
	second, err := st.CreateAnnotation(ctx, AnnotationInput{
		WebsiteID:   site.ID,
		Title:       "v2.0",
		Description: "launch",
		Category:    "deployment",
		At:          1_700_100_000,
	})
	if err != nil {
		t.Fatalf("CreateAnnotation second: %v", err)
	}

	all, err := st.ListAnnotations(ctx, site.ID, 0, 0)
	if err != nil {
		t.Fatalf("ListAnnotations: %v", err)
	}
	if len(all) != 2 || all[0].ID != first.ID || all[1].ID != second.ID {
		t.Fatalf("annotations = %+v", all)
	}
	inRange, err := st.ListAnnotations(ctx, site.ID, 1_700_050_000, 0)
	if err != nil {
		t.Fatalf("ListAnnotations range: %v", err)
	}
	if len(inRange) != 1 || inRange[0].ID != second.ID {
		t.Fatalf("range annotations = %+v", inRange)
	}
	otherList, err := st.ListAnnotations(ctx, other.ID, 0, 0)
	if err != nil || len(otherList) != 0 {
		t.Fatalf("other annotations = %+v, err = %v", otherList, err)
	}

	newTitle := "v2.1"
	newAt := int64(1_700_200_000)
	updated, err := st.UpdateAnnotation(ctx, site.ID, second.ID, AnnotationUpdate{Title: &newTitle, At: &newAt})
	if err != nil {
		t.Fatalf("UpdateAnnotation: %v", err)
	}
	if updated.Title != newTitle || updated.At != newAt {
		t.Fatalf("updated = %+v", updated)
	}
	if _, err := st.UpdateAnnotation(ctx, other.ID, second.ID, AnnotationUpdate{Title: &newTitle}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign update err = %v, want ErrNotFound", err)
	}
	if err := st.DeleteAnnotation(ctx, other.ID, second.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign delete err = %v, want ErrNotFound", err)
	}
	if err := st.DeleteAnnotation(ctx, site.ID, second.ID); err != nil {
		t.Fatalf("DeleteAnnotation: %v", err)
	}
}

func TestShareAnnotationsFlagPersists(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "Site", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	link, err := st.CreateShareLink(ctx, ShareLinkInput{
		WebsiteID:   site.ID,
		Name:        "Share",
		TokenHash:   "hash-1",
		TokenPrefix: "trickle_sh_x",
	})
	if err != nil {
		t.Fatalf("CreateShareLink: %v", err)
	}
	if link.IncludeAnnotations {
		t.Fatal("annotations must be hidden by default")
	}
	updated, err := st.UpdateShareAnnotations(ctx, site.ID, link.ID, true)
	if err != nil {
		t.Fatalf("UpdateShareAnnotations: %v", err)
	}
	if !updated.IncludeAnnotations {
		t.Fatal("annotations flag did not persist")
	}
	fetched, err := st.GetShareLink(ctx, link.ID)
	if err != nil {
		t.Fatalf("GetShareLink: %v", err)
	}
	if !fetched.IncludeAnnotations {
		t.Fatal("fetched share lost annotations flag")
	}
}
