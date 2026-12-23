package importer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Motues/trickle/internal/store"
)

// Options configures one import run.
type Options struct {
	// Format is auto, umami or plausible.
	Format string
	// TargetWebsiteID forces every record into one existing website.
	TargetWebsiteID string
	// DryRun reports counts and warnings without writing anything.
	DryRun bool
	// Restart ignores a saved checkpoint and imports from the first record.
	Restart bool
	// BatchSize is the number of events per committed transaction (default 500).
	BatchSize int
}

// Warning is one aggregated import warning.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Count   int64  `json:"count"`
}

type warningSet struct {
	order []string
	items map[string]*Warning
}

func newWarningSet() *warningSet {
	return &warningSet{items: make(map[string]*Warning)}
}

func (w *warningSet) Add(code, message string) {
	key := code + "\x00" + message
	if existing, ok := w.items[key]; ok {
		existing.Count++
		return
	}
	w.items[key] = &Warning{Code: code, Message: message, Count: 1}
	w.order = append(w.order, key)
}

func (w *warningSet) List() []Warning {
	out := make([]Warning, 0, len(w.order))
	for _, key := range w.order {
		out = append(out, *w.items[key])
	}
	return out
}

// Result summarizes an import or dry-run.
type Result struct {
	Format           string    `json:"format"`
	DryRun           bool      `json:"dryRun"`
	WebsitesMatched  int       `json:"websitesMatched"`
	WebsitesCreated  []string  `json:"websitesCreated"`
	Sessions         int64     `json:"sessions"`
	Events           int64     `json:"events"`
	EventsInserted   int64     `json:"eventsInserted"`
	EventsDuplicate  int64     `json:"eventsDuplicate"`
	EventsSkipped    int64     `json:"eventsSkipped"`
	RecordsProcessed int64     `json:"recordsProcessed"`
	ResumedFrom      int64     `json:"resumedFrom"`
	Warnings         []Warning `json:"warnings"`
}

// Run imports an Umami or Plausible export file into st.
func Run(ctx context.Context, st *store.Store, path string, opts Options) (Result, error) {
	if opts.BatchSize <= 0 {
		opts.BatchSize = 500
	}
	ds, err := loadDataset(path, opts.Format)
	if err != nil {
		return Result{}, err
	}
	warnings := newWarningSet()
	mapper, err := newSiteMapper(ctx, st, opts, ds.Websites, warnings)
	if err != nil {
		return Result{}, err
	}
	result := Result{
		Format:          ds.Format,
		DryRun:          opts.DryRun,
		WebsitesCreated: []string{},
	}

	explicitSessions := make(map[string]*store.Session)
	sessionSeen := make(map[string]struct{})

	// Explicit session rows are mapped first so event rows can borrow their
	// client/geo attributes and session properties.
	for _, raw := range ds.Sessions {
		rec := normalizeRecord(raw)
		sourceID := recordString(rec, "websiteid", "siteid")
		domain := recordString(rec, "domain", "sitedomain")
		siteName := recordString(rec, "sitename", "websitename")
		site, dedupKey, ok := mapper.resolve(ctx, sourceID, domain, siteName)
		if !ok {
			continue
		}
		sourceSessionID := recordString(rec, "sessionid", "id", "visitorid", "distinctid")
		if sourceSessionID == "" {
			warnings.Add("missing_session_id", "session record has no session_id")
			continue
		}
		sessionID := stableID("ses", site.ID, dedupKey, sourceSessionID)
		session := buildSession(rec, site.ID, sessionID, 0)
		if rawCreated, ok := lookup(rec, "createdat", "timestamp", "time", "date", "datetime"); ok {
			if createdAt, err := parseTimestamp(rawCreated); err == nil {
				session.CreatedAt = createdAt
			} else {
				warnings.Add("invalid_timestamp", fmt.Sprintf("session timestamp %q is invalid", stringVal(rawCreated)))
			}
		}
		propsMap, err := decodeProps(func() any {
			value, _ := lookup(rec, "sessionprops", "props", "properties")
			return value
		}())
		if err != nil {
			warnings.Add("invalid_props", "session properties are not valid JSON")
			propsMap = nil
		}
		if extra := ds.SessionData[sourceSessionID]; extra != nil {
			if propsMap == nil {
				propsMap = make(map[string]any)
			}
			for k, v := range extra {
				propsMap[k] = v
			}
		}
		session.Props = encodeProps(propsMap)
		if existing, ok := explicitSessions[sessionID]; ok {
			mergeSession(existing, &session)
		} else {
			copyOf := session
			explicitSessions[sessionID] = &copyOf
		}
		sessionSeen[sessionID] = struct{}{}
	}

	if !opts.DryRun && len(explicitSessions) > 0 {
		sessions := make([]store.Session, 0, len(explicitSessions))
		for _, session := range explicitSessions {
			sessions = append(sessions, *session)
		}
		sort.Slice(sessions, func(i, j int) bool { return sessions[i].ID < sessions[j].ID })
		for start := 0; start < len(sessions); start += opts.BatchSize {
			end := min(start+opts.BatchSize, len(sessions))
			if _, err := st.ImportBatch(ctx, sessions[start:end], nil); err != nil {
				return result, err
			}
		}
	}

	// Checkpoint handling applies to real runs only; a dry-run always walks the
	// whole file so its counts describe the complete export.
	startIndex := 0
	checkpointKey := ""
	sourceHash := ""
	if !opts.DryRun {
		absPath, err := filepath.Abs(path)
		if err != nil {
			absPath = path
		}
		info, statErr := os.Stat(path)
		modTime := int64(0)
		size := int64(0)
		if statErr == nil {
			modTime = info.ModTime().UnixNano()
			size = info.Size()
		}
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d", absPath, size, modTime)))
		sourceHash = hex.EncodeToString(sum[:])
		pathSum := sha256.Sum256([]byte(absPath))
		checkpointKey = "import:" + hex.EncodeToString(pathSum[:])[:16]
		if opts.Restart {
			if err := st.DeleteImportCheckpoint(ctx, checkpointKey); err != nil {
				return result, err
			}
		} else {
			hash, index, err := st.GetImportCheckpoint(ctx, checkpointKey)
			if err == nil && hash == sourceHash && index > 0 {
				if index > int64(len(ds.Events)) {
					index = int64(len(ds.Events))
				}
				startIndex = int(index)
			}
		}
		result.ResumedFrom = int64(startIndex)
	}

	batchEvents := make([]store.Event, 0, opts.BatchSize)
	batchSessions := make(map[string]*store.Session)
	seenDryKeys := make(map[string]struct{})

	flush := func(nextIndex int) error {
		if len(batchEvents) > 0 || len(batchSessions) > 0 {
			sessions := make([]store.Session, 0, len(batchSessions))
			for _, session := range batchSessions {
				sessions = append(sessions, *session)
			}
			sort.Slice(sessions, func(i, j int) bool { return sessions[i].ID < sessions[j].ID })
			if opts.DryRun {
				keysBySite := make(map[string][]string)
				for _, event := range batchEvents {
					if _, dup := seenDryKeys[event.SourceKey]; dup {
						result.EventsDuplicate++
						continue
					}
					seenDryKeys[event.SourceKey] = struct{}{}
					keysBySite[event.WebsiteID] = append(keysBySite[event.WebsiteID], event.SourceKey)
				}
				for siteID, keys := range keysBySite {
					existing, err := st.ExistingEventSourceKeys(ctx, siteID, keys)
					if err != nil {
						return err
					}
					for _, key := range keys {
						if existing[key] {
							result.EventsDuplicate++
						} else {
							result.EventsInserted++
						}
					}
				}
			} else {
				batchResult, err := st.ImportBatch(ctx, sessions, batchEvents)
				if err != nil {
					return err
				}
				result.EventsInserted += batchResult.EventsInserted
				result.EventsDuplicate += batchResult.EventsSkipped
			}
			batchEvents = batchEvents[:0]
			for key := range batchSessions {
				delete(batchSessions, key)
			}
		}
		if !opts.DryRun {
			if err := st.SaveImportCheckpoint(ctx, checkpointKey, sourceHash, int64(nextIndex)); err != nil {
				return err
			}
		}
		return nil
	}

	for index := startIndex; index < len(ds.Events); index++ {
		result.RecordsProcessed++
		rec := normalizeRecord(ds.Events[index])
		warnUnknownFields(rec, warnings)

		sourceID := recordString(rec, "websiteid", "siteid")
		domain := recordString(rec, "domain", "sitedomain")
		siteName := recordString(rec, "sitename", "websitename")
		if sourceID == "" && domain == "" {
			domain = recordString(rec, "hostname", "host")
		}
		site, dedupKey, ok := mapper.resolve(ctx, sourceID, domain, siteName)
		if !ok {
			result.EventsSkipped++
			continue
		}

		sourceSessionID := recordString(rec, "sessionid", "visitorid", "distinctid")
		if sourceSessionID == "" {
			sourceSessionID = recordString(rec, "visitid")
		}
		if sourceSessionID == "" {
			sourceSessionID = fmt.Sprintf("row:%d", index)
			warnings.Add("missing_session_id", "event record has no session_id; derived from its row number")
		}
		sessionID := stableID("ses", site.ID, dedupKey, sourceSessionID)
		sourceVisitID := recordString(rec, "visitid")
		if sourceVisitID == "" {
			sourceVisitID = sourceSessionID
		}
		visitID := stableID("vis", site.ID, dedupKey, sourceVisitID)

		rawTime, hasTime := lookup(rec, "createdat", "timestamp", "time", "date", "datetime", "occurredat")
		if !hasTime {
			result.EventsSkipped++
			warnings.Add("missing_timestamp", "event record has no timestamp")
			continue
		}
		createdAt, err := parseTimestamp(rawTime)
		if err != nil {
			result.EventsSkipped++
			warnings.Add("invalid_timestamp", fmt.Sprintf("event timestamp %q is invalid", stringVal(rawTime)))
			continue
		}

		eventName := eventNameValue(rec)
		eventType, err := eventTypeValue(rec, eventName)
		if err != nil {
			result.EventsSkipped++
			warnings.Add("invalid_event_type", err.Error())
			continue
		}

		pathRaw := recordString(rec, "urlpath", "path", "page", "urlpathname")
		urlRaw := recordString(rec, "url", "pageurl", "location")
		queryRaw := recordString(rec, "urlquery", "query")
		hostRaw := recordString(rec, "hostname", "host")
		path, query, hostname := splitURLParts(pathRaw, urlRaw, queryRaw, hostRaw)
		if hostname == "" {
			hostname = firstDomain(site.Domain)
		}
		referrerDomain, referrerPath := referrerParts(rec)

		eventID := recordString(rec, "eventid", "id")
		basePropsRaw, _ := lookup(rec, "props", "properties", "eventprops", "eventproperties", "data")
		propsMap, propsErr := decodeProps(basePropsRaw)
		if propsErr != nil {
			warnings.Add("invalid_props", "event properties are not valid JSON")
			propsMap = nil
		}
		if eventID != "" {
			if extra := ds.EventData[eventID]; extra != nil {
				if propsMap == nil {
					propsMap = make(map[string]any)
				}
				for k, v := range extra {
					propsMap[k] = v
				}
			}
		}
		props := encodeProps(propsMap)

		idPart := eventID
		if idPart == "" {
			idPart = fmt.Sprintf("row:%d", index)
		}
		eventKey := sourceKey("import", "evt", dedupKey, idPart)

		event := store.Event{
			WebsiteID:      site.ID,
			SessionID:      sessionID,
			VisitID:        visitID,
			CreatedAt:      createdAt,
			EventType:      eventType,
			URLPath:        path,
			URLQuery:       query,
			PageTitle:      recordString(rec, "pagetitle", "title"),
			Hostname:       hostname,
			ReferrerPath:   referrerPath,
			ReferrerDomain: referrerDomain,
			UTMSource:      recordString(rec, "utmsource"),
			UTMMedium:      recordString(rec, "utmmedium"),
			UTMCampaign:    recordString(rec, "utmcampaign"),
			UTMContent:     recordString(rec, "utmcontent"),
			UTMTerm:        recordString(rec, "utmterm"),
			EventName:      eventName,
			Tag:            recordString(rec, "tag"),
			Props:          props,
			LCP:            optionalFloat(rec, "lcp"),
			INP:            optionalFloat(rec, "inp"),
			CLS:            optionalFloat(rec, "cls"),
			FCP:            optionalFloat(rec, "fcp"),
			TTFB:           optionalFloat(rec, "ttfb"),
			SourceKey:      eventKey,
		}

		var session store.Session
		if existing, ok := explicitSessions[sessionID]; ok {
			session = *existing
			mergeSessionAttributesFromRecord(&session, rec)
			if session.CreatedAt == 0 || createdAt < session.CreatedAt {
				session.CreatedAt = createdAt
			}
			if session.DistinctID == "" {
				session.DistinctID = recordString(rec, "distinctid", "userid", "visitorid")
			}
		} else {
			session = buildSession(rec, site.ID, sessionID, createdAt)
			session.DistinctID = recordString(rec, "distinctid", "userid", "visitorid")
		}
		session.ID = sessionID
		session.WebsiteID = site.ID
		if session.Props == "" {
			session.Props = "{}"
		}
		if inBatch, ok := batchSessions[sessionID]; ok {
			mergeSession(inBatch, &session)
		} else {
			copyOf := session
			batchSessions[sessionID] = &copyOf
		}
		sessionSeen[sessionID] = struct{}{}
		result.Events++
		batchEvents = append(batchEvents, event)
		if len(batchEvents) >= opts.BatchSize {
			if err := flush(index + 1); err != nil {
				return result, err
			}
		}
	}

	if err := flush(len(ds.Events)); err != nil {
		return result, err
	}

	result.WebsitesMatched = len(mapper.usedExisting)
	result.WebsitesCreated = mapper.createdNames
	if result.WebsitesCreated == nil {
		result.WebsitesCreated = []string{}
	}
	result.Sessions = int64(len(sessionSeen))
	result.Warnings = warnings.List()
	return result, nil
}

type siteMapper struct {
	st           *store.Store
	dryRun       bool
	target       *store.Website
	existingID   map[string]*store.Website
	existingDo   map[string]*store.Website
	existingNm   map[string]*store.Website
	source       map[string]sourceWebsite
	sourceList   []sourceWebsite
	created      map[string]*store.Website
	createdNames []string
	usedExisting map[string]struct{}
	warnings     *warningSet
}

func newSiteMapper(ctx context.Context, st *store.Store, opts Options, sourceSites []sourceWebsite, warnings *warningSet) (*siteMapper, error) {
	m := &siteMapper{
		st:           st,
		dryRun:       opts.DryRun,
		existingID:   make(map[string]*store.Website),
		existingDo:   make(map[string]*store.Website),
		existingNm:   make(map[string]*store.Website),
		source:       make(map[string]sourceWebsite),
		sourceList:   sourceSites,
		created:      make(map[string]*store.Website),
		usedExisting: make(map[string]struct{}),
		warnings:     warnings,
	}
	sites, err := st.ListWebsites(ctx)
	if err != nil {
		return nil, err
	}
	for i := range sites {
		m.addExisting(&sites[i])
	}
	for _, sourceSite := range sourceSites {
		if sourceSite.ID != "" {
			m.source[strings.ToLower(strings.TrimSpace(sourceSite.ID))] = sourceSite
		}
	}
	if strings.TrimSpace(opts.TargetWebsiteID) != "" {
		target, err := st.GetWebsite(ctx, strings.TrimSpace(opts.TargetWebsiteID))
		if err != nil {
			return nil, fmt.Errorf("import target website: %w", err)
		}
		m.target = target
		m.usedExisting[target.ID] = struct{}{}
	}
	return m, nil
}

func (m *siteMapper) addExisting(site *store.Website) {
	m.existingID[strings.ToLower(site.ID)] = site
	m.existingNm[strings.ToLower(strings.TrimSpace(site.Name))] = site
	for _, token := range strings.FieldsFunc(site.Domain, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	}) {
		token = strings.TrimSpace(token)
		token = strings.TrimPrefix(token, "*.")
		token = strings.TrimPrefix(token, ".")
		if normalized := normalizeDomain(token); normalized != "" {
			m.existingDo[normalized] = site
		}
	}
}

func (m *siteMapper) resolve(ctx context.Context, sourceID, domain, siteName string) (*store.Website, string, bool) {
	sourceIDKey := strings.ToLower(strings.TrimSpace(sourceID))
	if m.target != nil {
		key := sourceIDKey
		if key == "" {
			key = normalizeDomain(domain)
		}
		if key == "" {
			key = m.target.ID
		}
		return m.target, key, true
	}

	sourceSite, hasMeta := m.source[sourceIDKey]
	if !hasMeta && sourceIDKey == "" && len(m.sourceList) == 1 {
		sourceSite = m.sourceList[0]
		hasMeta = true
	}
	if hasMeta {
		if domain == "" {
			domain = sourceSite.Domain
		}
		if siteName == "" {
			siteName = sourceSite.Name
		}
		if sourceIDKey == "" && sourceSite.ID != "" {
			sourceIDKey = strings.ToLower(strings.TrimSpace(sourceSite.ID))
		}
	}
	normalizedDomain := normalizeDomain(domain)
	if sourceIDKey != "" {
		if site, ok := m.existingID[sourceIDKey]; ok {
			m.usedExisting[site.ID] = struct{}{}
			return site, sourceIDKey, true
		}
		if !hasMeta {
			// The source ID may be a domain-like identifier.
			if normalizedDomain == "" {
				normalizedDomain = normalizeDomain(sourceID)
			}
		}
	}
	if normalizedDomain != "" {
		if site, ok := m.existingDo[normalizedDomain]; ok {
			m.usedExisting[site.ID] = struct{}{}
			return site, m.dedupKey(sourceIDKey, normalizedDomain, siteName, site.ID), true
		}
	}
	if siteName != "" {
		if site, ok := m.existingNm[strings.ToLower(strings.TrimSpace(siteName))]; ok {
			m.usedExisting[site.ID] = struct{}{}
			return site, m.dedupKey(sourceIDKey, normalizedDomain, siteName, site.ID), true
		}
	}
	if !hasMeta && normalizedDomain == "" && siteName == "" {
		if sourceIDKey != "" {
			m.warnings.Add("unmapped_website", fmt.Sprintf("no Trickle website matches source website %q", sourceID))
		}
		return nil, "", false
	}

	name := strings.TrimSpace(siteName)
	if name == "" {
		name = normalizedDomain
	}
	if name == "" {
		name = "Imported " + sourceIDKey
	}
	if len(name) > 100 {
		name = name[:100]
	}
	timezone := "UTC"
	if hasMeta && strings.TrimSpace(sourceSite.Timezone) != "" {
		if _, err := time.LoadLocation(strings.TrimSpace(sourceSite.Timezone)); err == nil {
			timezone = strings.TrimSpace(sourceSite.Timezone)
		} else {
			m.warnings.Add("invalid_timezone", fmt.Sprintf("timezone %q is not valid; using UTC", sourceSite.Timezone))
		}
	}
	createKey := strings.ToLower(name) + "|" + normalizedDomain
	if existing, ok := m.created[createKey]; ok {
		return existing, m.dedupKey(sourceIDKey, normalizedDomain, siteName, existing.ID), true
	}
	if m.dryRun {
		site := &store.Website{
			ID:       stableID("dryrun", createKey),
			Name:     name,
			Domain:   normalizedDomain,
			Timezone: timezone,
		}
		m.created[createKey] = site
		m.createdNames = append(m.createdNames, name)
		return site, m.dedupKey(sourceIDKey, normalizedDomain, siteName, site.ID), true
	}
	site, err := m.st.CreateWebsite(ctx, name, normalizedDomain, timezone)
	if err != nil {
		m.warnings.Add("create_website_failed", fmt.Sprintf("could not create website %q: %v", name, err))
		return nil, "", false
	}
	m.addExisting(site)
	m.created[createKey] = site
	m.createdNames = append(m.createdNames, site.Name)
	return site, m.dedupKey(sourceIDKey, normalizedDomain, siteName, site.ID), true
}

func (m *siteMapper) dedupKey(sourceID, domain, name, siteID string) string {
	switch {
	case sourceID != "":
		return sourceID
	case domain != "":
		return "domain:" + domain
	case name != "":
		return "name:" + strings.ToLower(strings.TrimSpace(name))
	default:
		return siteID
	}
}

func buildSession(rec map[string]any, websiteID, sessionID string, createdAt int64) store.Session {
	session := store.Session{
		ID:         sessionID,
		WebsiteID:  websiteID,
		Browser:    recordString(rec, "browser", "browsername"),
		OS:         recordString(rec, "os", "osname"),
		Device:     recordString(rec, "device", "devicetype"),
		Screen:     recordString(rec, "screen"),
		Language:   recordString(rec, "language", "locale"),
		Country:    recordString(rec, "country", "countrycode"),
		Region:     recordString(rec, "region", "regionname"),
		City:       recordString(rec, "city"),
		DistinctID: recordString(rec, "distinctid"),
		Props:      "{}",
		CreatedAt:  createdAt,
	}
	return session
}

func mergeSessionAttributesFromRecord(session *store.Session, rec map[string]any) {
	if session.Browser == "" {
		session.Browser = recordString(rec, "browser", "browsername")
	}
	if session.OS == "" {
		session.OS = recordString(rec, "os", "osname")
	}
	if session.Device == "" {
		session.Device = recordString(rec, "device", "devicetype")
	}
	if session.Screen == "" {
		session.Screen = recordString(rec, "screen")
	}
	if session.Language == "" {
		session.Language = recordString(rec, "language", "locale")
	}
	if session.Country == "" {
		session.Country = recordString(rec, "country", "countrycode")
	}
	if session.Region == "" {
		session.Region = recordString(rec, "region", "regionname")
	}
	if session.City == "" {
		session.City = recordString(rec, "city")
	}
}

func mergeSession(dst, src *store.Session) {
	if dst.Browser == "" {
		dst.Browser = src.Browser
	}
	if dst.OS == "" {
		dst.OS = src.OS
	}
	if dst.Device == "" {
		dst.Device = src.Device
	}
	if dst.Screen == "" {
		dst.Screen = src.Screen
	}
	if dst.Language == "" {
		dst.Language = src.Language
	}
	if dst.Country == "" {
		dst.Country = src.Country
	}
	if dst.Region == "" {
		dst.Region = src.Region
	}
	if dst.City == "" {
		dst.City = src.City
	}
	if dst.DistinctID == "" {
		dst.DistinctID = src.DistinctID
	}
	if dst.Props == "" || dst.Props == "{}" {
		if src.Props != "" {
			dst.Props = src.Props
		}
	}
	if dst.CreatedAt == 0 || (src.CreatedAt > 0 && src.CreatedAt < dst.CreatedAt) {
		dst.CreatedAt = src.CreatedAt
	}
}

func firstDomain(raw string) string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	if len(fields) == 0 {
		return ""
	}
	return normalizeDomain(fields[0])
}
