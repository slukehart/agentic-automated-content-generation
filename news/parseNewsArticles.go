package news

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"os"
	"sort"
	"strings"
	"time"

	"cloud.google.com/go/bigquery"
	"content-generation-automation/metadata"

	grok "github.com/SimonMorphy/grok-go"
	"github.com/joho/godotenv"
	"google.golang.org/api/iterator"
)

type AiArticleParameters struct {
	ArticleUrl   string `json:"articleUrl"`
	ArticleTitle string `json:"articleTitle"`
}

// EnrichedNewsContent contains the summary and metadata for a news article
type EnrichedNewsContent struct {
	Summary  string
	Metadata metadata.LLMMetadataResponse
}

// discoveryCandidate is one article surfaced by either BigQuery discovery query,
// before relevance/significance scoring.
type discoveryCandidate struct {
	ID        int
	URL       string
	Domain    string
	Title     string
	Topic     string // "finance" or "politics"
	Actor     string // politics only: the matched named political institution
	EventCode string // politics only: the matched CAMEO event code
}

// financialWires is the domain allowlist for finance discovery. Unlike politics,
// genuinely market-moving financial news is wire-driven — everyone gets Fed/IMF/
// earnings news from the same handful of primary sources near-simultaneously —
// so restricting to major outlets cuts small-cap PR noise without the risk a
// political-story allowlist has (see politicalInstitutions below).
var financialWires = []string{
	"reuters.com", "bloomberg.com", "cnbc.com", "wsj.com", "ft.com", "barrons.com",
	"marketwatch.com", "apnews.com", "economist.com", "businessinsider.com",
	"forbes.com", "fortune.com", "investors.com", "axios.com", "finance.yahoo.com",
}

// politicalInstitutions restricts politics discovery to named institutions rather
// than generic actor-type codes (GOV/ELI/JUD alone matches generic role words like
// "AUTHORITIES" or "JUDGE" on routine local crime). No domain allowlist here —
// tested one, and it missed a real story that broke across 10+ regional outlets
// before reaching any national brand.
var politicalInstitutions = []string{
	"THE WHITE HOUSE", "WHITE HOUSE", "CONGRESS", "SENATE", "HOUSE OF REPRESENTATIVES",
	"SUPREME COURT", "FEDERAL COURT", "ATTORNEY GENERAL", "SECRETARY OF STATE",
	"CABINET", "FBI", "DHS", "ICE", "DEPARTMENT OF JUSTICE", "DOJ", "PENTAGON",
	"STATE DEPARTMENT", "TREASURY", "CIA", "HOMELAND SECURITY",
}

const pageTitleRegex = `<PAGE_TITLE>(.*?)</PAGE_TITLE>`

// financeDiscoveryQuery finds finance candidates via GDELT's GKG table: two
// economic themes ANDed together (single-theme matching lets unrelated content
// through), English-language originals only, restricted to major financial wires.
const financeDiscoveryQuery = `
DECLARE financial_wires ARRAY<STRING> DEFAULT [` + "`FINANCIAL_WIRES`" + `];

SELECT url, domain, title, 'finance' as topic, '' as actor, '' as event_code
FROM (
  SELECT
    DocumentIdentifier as url,
    ANY_VALUE(SourceCommonName) as domain,
    ANY_VALUE(REGEXP_EXTRACT(Extras, r'` + pageTitleRegex + `')) as title
  FROM ` + "`gdelt-bq.gdeltv2.gkg_partitioned`" + `
  WHERE _PARTITIONTIME >= TIMESTAMP_SUB(CURRENT_TIMESTAMP(), INTERVAL 24 HOUR)
    AND TranslationInfo IS NULL
    AND V2Themes LIKE '%ECON_STOCKMARKET%'
    AND V2Themes LIKE '%ECON_INTEREST_RATES%'
    AND SourceCommonName IN UNNEST(financial_wires)
  GROUP BY 1
)
WHERE title IS NOT NULL
`

// politicsDiscoveryQuery finds politics candidates via GDELT's Events table:
// CAMEO codes for arrest/detain (173), impose sanction (172), expel/deport (174),
// restricted to US actors/location and a named political institution (see
// politicalInstitutions). Titles aren't in Events, so this joins to GKG on URL.
const politicsDiscoveryQuery = `
DECLARE political_institutions ARRAY<STRING> DEFAULT [` + "`POLITICAL_INSTITUTIONS`" + `];

WITH events AS (
  SELECT
    SOURCEURL as url,
    EventCode as event_code,
    CASE WHEN Actor1Type1Code IN ('GOV','ELI','JUD') THEN Actor1Name ELSE Actor2Name END as actor
  FROM ` + "`gdelt-bq.gdeltv2.events_partitioned`" + `
  WHERE _PARTITIONTIME >= TIMESTAMP_SUB(CURRENT_TIMESTAMP(), INTERVAL 24 HOUR)
    AND EventCode IN ('173','172','174')
    AND (Actor1CountryCode = 'USA' OR Actor2CountryCode = 'USA' OR ActionGeo_CountryCode = 'US')
    AND (Actor1Type1Code IN ('GOV','ELI','JUD') OR Actor2Type1Code IN ('GOV','ELI','JUD'))
)
SELECT DISTINCT
  e.url,
  gkg.SourceCommonName as domain,
  REGEXP_EXTRACT(gkg.Extras, r'` + pageTitleRegex + `') as title,
  'politics' as topic,
  e.actor,
  e.event_code
FROM events e
JOIN ` + "`gdelt-bq.gdeltv2.gkg_partitioned`" + ` gkg
  ON gkg.DocumentIdentifier = e.url
WHERE e.actor IN UNNEST(political_institutions)
  AND REGEXP_EXTRACT(gkg.Extras, r'` + pageTitleRegex + `') IS NOT NULL
`

// bqStringList renders a Go string slice as a quoted, comma-separated SQL list
// for substitution into a DECLARE ... ARRAY<STRING> DEFAULT [...] statement.
func bqStringList(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = "'" + strings.ReplaceAll(v, "'", "\\'") + "'"
	}
	return strings.Join(quoted, ",")
}

// runDiscoveryQuery executes a BigQuery discovery query and scans results into
// discoveryCandidate rows, decoding HTML entities in titles along the way.
func runDiscoveryQuery(ctx context.Context, client *bigquery.Client, sql string) ([]discoveryCandidate, error) {
	q := client.Query(sql)
	it, err := q.Read(ctx)
	if err != nil {
		return nil, fmt.Errorf("query failed: %w", err)
	}

	var candidates []discoveryCandidate
	for {
		var row struct {
			URL       string `bigquery:"url"`
			Domain    string `bigquery:"domain"`
			Title     string `bigquery:"title"`
			Topic     string `bigquery:"topic"`
			Actor     string `bigquery:"actor"`
			EventCode string `bigquery:"event_code"`
		}
		err := it.Next(&row)
		if err == iterator.Done {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("row scan failed: %w", err)
		}
		candidates = append(candidates, discoveryCandidate{
			URL:       row.URL,
			Domain:    row.Domain,
			Title:     html.UnescapeString(row.Title),
			Topic:     row.Topic,
			Actor:     row.Actor,
			EventCode: row.EventCode,
		})
	}
	return candidates, nil
}

// fetchFinanceCandidates runs the finance discovery query.
func fetchFinanceCandidates(ctx context.Context, client *bigquery.Client) ([]discoveryCandidate, error) {
	sql := strings.ReplaceAll(financeDiscoveryQuery, "`FINANCIAL_WIRES`", bqStringList(financialWires))
	return runDiscoveryQuery(ctx, client, sql)
}

// fetchPoliticsCandidates runs the politics discovery query.
func fetchPoliticsCandidates(ctx context.Context, client *bigquery.Client) ([]discoveryCandidate, error) {
	sql := strings.ReplaceAll(politicsDiscoveryQuery, "`POLITICAL_INSTITUTIONS`", bqStringList(politicalInstitutions))
	return runDiscoveryQuery(ctx, client, sql)
}

// candidateScore is one entry of the Grok relevance/significance scoring response.
type candidateScore struct {
	ID        int    `json:"id"`
	Score     float64 `json:"score"`
	Duplicate bool   `json:"duplicate"`
	Reason    string `json:"reason"`
}

// minRelevanceScore is the floor a candidate must clear to be selected. Below
// this, the pool is treated as having nothing worth producing a video from.
const minRelevanceScore = 5.0

// scoreCandidates asks Grok to score every candidate's title for genuine
// relevance (not an incidental mention) and real-world significance, and to
// flag cross-domain duplicates of the same underlying story. One batched call
// covering the whole pool, not one call per candidate.
func scoreCandidates(ctx context.Context, apiKey string, candidates []discoveryCandidate) (map[int]candidateScore, error) {
	var listing strings.Builder
	for _, c := range candidates {
		fmt.Fprintf(&listing, "%d. [%s] \"%s\" (source: %s", c.ID, c.Topic, c.Title, c.Domain)
		if c.Actor != "" {
			fmt.Fprintf(&listing, ", actor: %s, event: %s", c.Actor, c.EventCode)
		}
		listing.WriteString(")\n")
	}

	systemPrompt := `You are screening candidate news articles for an automated finance/politics video news channel.
For EACH candidate, score 0-10 on two things combined into one score:
- RELEVANCE: is this genuinely about US finance/markets or US politics/government action, not an incidental mention?
- SIGNIFICANCE: would a general audience consider this a real, notable story with broad impact (not routine local crime, not a stock forum post, not an op-ed/advocacy piece, not a single company's press release)?

Also flag duplicates: if multiple candidates clearly describe the same underlying story, give the single best-sourced one the high score and mark the rest "duplicate": true.

Return ONLY a JSON array, one object per candidate id, shape:
[{"id": 0, "score": 7, "duplicate": false, "reason": "one short phrase"}, ...]
No markdown, no prose, just the JSON array covering every id.`

	client, err := grok.NewClientWithOptions(apiKey, grok.WithTimeout(2*time.Minute))
	if err != nil {
		return nil, fmt.Errorf("failed to create grok client: %w", err)
	}

	request := &grok.ChatCompletionRequest{
		Model: "grok-3",
		Messages: []grok.ChatCompletionMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: "Candidates:\n" + listing.String()},
		},
		Temperature: 0.2,
		MaxTokens:   6000,
	}
	request.StreamOptions.IncludeUsage = true

	response, err := grok.CreateChatCompletion(ctx, client, request)
	if err != nil {
		return nil, fmt.Errorf("grok scoring call failed: %w", err)
	}
	if len(response.Choices) == 0 {
		return nil, fmt.Errorf("grok returned no choices")
	}

	raw := strings.TrimSpace(response.Choices[0].Message.Content)
	raw = strings.TrimPrefix(raw, "```json")
	raw = strings.TrimPrefix(raw, "```")
	raw = strings.TrimSuffix(raw, "```")
	raw = strings.TrimSpace(raw)

	var scores []candidateScore
	if err := json.Unmarshal([]byte(raw), &scores); err != nil {
		return nil, fmt.Errorf("failed to parse grok scoring response: %w (raw: %s)", err, truncate(raw, 500))
	}

	byID := make(map[int]candidateScore, len(scores))
	for _, s := range scores {
		byID[s.ID] = s
	}
	return byID, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// ParseNewsArticles runs the full discovery pipeline: finance (GKG themes +
// financial-wire allowlist) and politics (CAMEO codes + named-institution
// allowlist) candidates are pulled from GDELT's public BigQuery dataset, scored
// in one batched Grok call for relevance and significance, and the
// highest-scored candidate above minRelevanceScore is returned. Fails the run
// if nothing clears the bar — an empty/low-quality pool is an accepted outcome,
// not an error to work around.
func ParseNewsArticles() AiArticleParameters {
	if err := godotenv.Load(); err != nil {
		log.Printf("Warning: Error loading .env file: %v", err)
	}

	projectID := os.Getenv("GCP_PROJECT_ID")
	if projectID == "" {
		log.Fatal("GCP_PROJECT_ID environment variable not set")
	}
	xaiKey := os.Getenv("X_AI_KEY")
	if xaiKey == "" {
		log.Fatal("X_AI_KEY environment variable not set")
	}

	ctx := context.Background()
	client, err := bigquery.NewClient(ctx, projectID)
	if err != nil {
		log.Fatalf("Error creating BigQuery client: %v", err)
	}
	defer client.Close()

	finance, err := fetchFinanceCandidates(ctx, client)
	if err != nil {
		log.Printf("Warning: finance discovery failed: %v", err)
	}
	politics, err := fetchPoliticsCandidates(ctx, client)
	if err != nil {
		log.Printf("Warning: politics discovery failed: %v", err)
	}

	candidates := append(finance, politics...)
	if len(candidates) == 0 {
		log.Fatal("Error getting news articles: no finance or politics candidates found")
	}
	for i := range candidates {
		candidates[i].ID = i
	}

	fmt.Printf("Discovery found %d candidates (%d finance, %d politics)\n", len(candidates), len(finance), len(politics))

	scores, err := scoreCandidates(ctx, xaiKey, candidates)
	if err != nil {
		log.Fatalf("Error scoring candidates: %v", err)
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		return scores[candidates[i].ID].Score > scores[candidates[j].ID].Score
	})

	winner := candidates[0]
	winnerScore := scores[winner.ID]
	if winnerScore.Score < minRelevanceScore {
		log.Fatalf("Error getting news articles: no candidate cleared the relevance bar (best score %.1f: %q)", winnerScore.Score, winner.Title)
	}

	fmt.Printf("Selected: %q (%s, score %.1f: %s)\n", winner.Title, winner.Domain, winnerScore.Score, winnerScore.Reason)

	return AiArticleParameters{
		ArticleUrl:   winner.URL,
		ArticleTitle: winner.Title,
	}
}
