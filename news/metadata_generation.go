package news

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"content-generation-automation/metadata"

	"github.com/joho/godotenv"
	"golang.org/x/net/html"
)

// maxArticleTextChars bounds how much fetched article text is sent to the
// model, to keep token cost predictable regardless of page length.
const maxArticleTextChars = 12000

var whitespaceRegexp = regexp.MustCompile(`\s+`)

// skipTags are elements whose text content is never part of an article's
// actual body (scripts, styles, nav/header/footer chrome).
var skipTags = map[string]bool{
	"script": true, "style": true, "noscript": true,
	"nav": true, "footer": true, "header": true, "svg": true,
}

// fetchArticleText retrieves articleURL and extracts its visible text, so
// GenerateEnrichedNewsContent can give the model the real article instead of
// letting it guess content from the title alone (see that function's comment
// for why that distinction matters). Returns "" on any failure — the prompt
// is written to handle an empty article text by refusing to fabricate
// content rather than erroring.
func fetchArticleText(ctx context.Context, articleURL string) string {
	req, err := http.NewRequestWithContext(ctx, "GET", articleURL, nil)
	if err != nil {
		log.Printf("Warning: failed to build article fetch request: %v", err)
		return ""
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; ContentGenerationBot/1.0)")

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("Warning: failed to fetch article: %v", err)
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		log.Printf("Warning: article fetch returned status %d", resp.StatusCode)
		return ""
	}

	doc, err := html.Parse(resp.Body)
	if err != nil {
		log.Printf("Warning: failed to parse article HTML: %v", err)
		return ""
	}

	text := extractVisibleText(doc)
	if len(text) > maxArticleTextChars {
		text = text[:maxArticleTextChars]
	}
	return text
}

// extractVisibleText walks a parsed HTML document and concatenates the text
// of every text node outside skipTags elements, collapsing whitespace.
func extractVisibleText(doc *html.Node) string {
	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && skipTags[n.Data] {
			return
		}
		if n.Type == html.TextNode {
			if t := strings.TrimSpace(n.Data); t != "" {
				sb.WriteString(t)
				sb.WriteString(" ")
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return strings.TrimSpace(whitespaceRegexp.ReplaceAllString(sb.String(), " "))
}

// xaiResponsesRequest/Response model the subset of x.ai's Responses API
// (https://api.x.ai/v1/responses) this package needs.
type xaiResponsesRequest struct {
	Model string                `json:"model"`
	Input []xaiResponsesMessage `json:"input"`
}

type xaiResponsesMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type xaiResponsesResponse struct {
	Output []struct {
		Type    string `json:"type"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"output"`
}

// outputText concatenates the text of every output_text content item across
// all message-type output items in a Responses API result.
func (r *xaiResponsesResponse) outputText() string {
	var sb strings.Builder
	for _, item := range r.Output {
		if item.Type != "message" {
			continue
		}
		for _, c := range item.Content {
			if c.Type == "output_text" {
				sb.WriteString(c.Text)
			}
		}
	}
	return sb.String()
}

// generationModel is grok-4.7 for its lower per-token pricing ($2/$6 per M
// in/out vs grok-3's $3/$15) — safe to use here since this call no longer
// does agentic web search (see fetchArticleText): that approach was measured
// at ~30x the cost of a plain completion for fetching one already-known URL
// (3 autonomous search calls, ~100x the input tokens), for no quality benefit
// over fetching the one URL ourselves and feeding it the real content.
const generationModel = "grok-4.7"

// GenerateEnrichedNewsContent generates news summary with platform metadata.
// Fetches the real article text at article.ArticleUrl ourselves (fetchArticleText)
// and gives it directly to the model, rather than asking the model to find or
// guess the content itself — grok-3/4.7 have no real way to fetch a URL in a
// plain completion call, and were observed fabricating details (including a
// wrong publish year) by pattern-matching the headline against training data.
func GenerateEnrichedNewsContent(article AiArticleParameters) (*EnrichedNewsContent, error) {
	err := godotenv.Load()
	if err != nil {
		log.Printf("Warning: Error loading .env file: %v", err)
	}

	apiKey := os.Getenv("X_AI_KEY")
	if apiKey == "" {
		return nil, fmt.Errorf("X_AI_KEY environment variable not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	articleText := fetchArticleText(ctx, article.ArticleUrl)
	if articleText == "" {
		log.Printf("Warning: could not fetch article text for %s; summary will rely on title only", article.ArticleUrl)
	}

	systemPrompt := metadata.MetadataGenerationPrompt()
	userPrompt := metadata.UserPromptForArticle(article.ArticleTitle, article.ArticleUrl, articleText)

	fmt.Printf("Generating enriched content with metadata for: %s\n", article.ArticleTitle)

	reqBody, err := json.Marshal(xaiResponsesRequest{
		Model: generationModel,
		Input: []xaiResponsesMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userPrompt},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", "https://api.x.ai/v1/responses", bytes.NewReader(reqBody))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	httpReq.Header.Set("Content-Type", "application/json")

	httpClient := &http.Client{Timeout: 5 * time.Minute}
	resp, err := httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("x.ai responses API request failed with status %d: %s", resp.StatusCode, string(bodyBytes))
	}

	var responsesResult xaiResponsesResponse
	if err := json.Unmarshal(bodyBytes, &responsesResult); err != nil {
		return nil, fmt.Errorf("failed to parse responses API result: %w", err)
	}

	// Extract the JSON response
	rawResponse := responsesResult.outputText()
	if rawResponse == "" {
		return nil, fmt.Errorf("no output text from Grok (raw body: %s)", truncate(string(bodyBytes), 500))
	}

	// Clean up response (remove markdown code blocks if present)
	rawResponse = strings.TrimSpace(rawResponse)
	rawResponse = strings.TrimPrefix(rawResponse, "```json")
	rawResponse = strings.TrimPrefix(rawResponse, "```")
	rawResponse = strings.TrimSuffix(rawResponse, "```")
	rawResponse = strings.TrimSpace(rawResponse)

	// Debug output
	fmt.Printf("Raw LLM response length: %d chars\n", len(rawResponse))
	if len(rawResponse) < 100 {
		fmt.Printf("Raw response: %s\n", rawResponse)
	}

	// Parse the JSON response
	var metadataResponse metadata.LLMMetadataResponse
	if err := json.Unmarshal([]byte(rawResponse), &metadataResponse); err != nil {
		// Log the error and response for debugging
		fmt.Printf("Failed to parse LLM response as JSON. Error: %v\n", err)
		fmt.Printf("Response (first 500 chars): %s\n", rawResponse[:min(500, len(rawResponse))])
		return nil, fmt.Errorf("failed to parse LLM JSON response: %w", err)
	}

	// Validate that we got content
	if metadataResponse.Summary == "" {
		return nil, fmt.Errorf("LLM returned empty summary")
	}

	return &EnrichedNewsContent{
		Summary:  metadataResponse.Summary,
		Metadata: metadataResponse,
	}, nil
}

// BackgroundImageResult contains the path to the generated background image
type BackgroundImageResult struct {
	ImagePath string
	ImageURL  string // For future use if we want to upload to cloud storage
}

// GenerateNewsroomBackground generates a newsroom background image using X.AI's Grok image generation API
func GenerateNewsroomBackground(prompt string) (*BackgroundImageResult, error) {
	err := godotenv.Load()
	if err != nil {
		log.Printf("Warning: Error loading .env file: %v", err)
	}

	apiKey := os.Getenv("X_AI_KEY")
	if apiKey == "" {
		return nil, fmt.Errorf("X_AI_KEY environment variable not set")
	}

	// Use default prompt if none provided
	if prompt == "" {
		prompt = "A good-looking female news broadcaster with straight blonde hair and blue eyes, sitting " +
			"upright at a modern news desk, facing the camera directly with a warm confident expression, " +
			"hands resting naturally on the desk. Shot on an 85mm portrait lens with shallow depth of " +
			"field: the broadcaster is in sharp focus in the foreground, while the background sits " +
			"clearly further back in space and is slightly softer/out of focus, creating visible spatial " +
			"separation between subject and backdrop rather than looking flat or pasted on. Background: " +
			"a modern newsroom with dark blue tones, large screens showing blurred abstract news graphics " +
			"(no legible text), sleek furniture, and ambient studio lighting that rims the subject to " +
			"further separate her from the backdrop. Portrait orientation, cinematic, high quality, " +
			"photorealistic."
	}

	fmt.Printf("Generating newsroom background image...\n")
	fmt.Printf("Prompt: %s\n", prompt)

	// Create image generation request body
	type imageGenRequest struct {
		Model          string `json:"model"`
		Prompt         string `json:"prompt"`
		N              int    `json:"n"`
		ResponseFormat string `json:"response_format"`
		AspectRatio    string `json:"aspect_ratio"`
	}

	reqBody := imageGenRequest{
		Model:          "grok-imagine-image-2.0",
		Prompt:         prompt,
		N:              1,
		ResponseFormat: "b64_json",
		AspectRatio:    "9:16",
	}

	requestData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	// Create HTTP request to X.AI API
	apiURL := "https://api.x.ai/v1/images/generations"
	req, err := http.NewRequest("POST", apiURL, bytes.NewBuffer(requestData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")

	// Send request with timeout
	client := &http.Client{
		Timeout: 5 * time.Minute,
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	// Read response body
	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	// Check status code
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API request failed with status %d: %s", resp.StatusCode, string(bodyBytes))
	}

	// Parse response
	type imageGenResponse struct {
		Data []struct {
			B64JSON string `json:"b64_json"`
		} `json:"data"`
	}

	var response imageGenResponse
	if err := json.Unmarshal(bodyBytes, &response); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	// Check if we got any images back
	if len(response.Data) == 0 {
		return nil, fmt.Errorf("no images returned from X.AI API")
	}

	// Get the base64 encoded image data
	imageData := response.Data[0].B64JSON
	if imageData == "" {
		return nil, fmt.Errorf("no image data in response")
	}

	// Decode base64 image
	imageBytes, err := base64.StdEncoding.DecodeString(imageData)
	if err != nil {
		return nil, fmt.Errorf("failed to decode base64 image: %w", err)
	}

	// Create backgrounds directory if it doesn't exist
	backgroundsDir := "backgrounds"
	if err := os.MkdirAll(backgroundsDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create backgrounds directory: %w", err)
	}

	// Generate filename with timestamp
	// Note: Grok returns JPEG images regardless of what we ask for
	timestamp := time.Now().Format("20060102_150405")
	filename := fmt.Sprintf("newsroom_%s.jpg", timestamp)
	imagePath := filepath.Join(backgroundsDir, filename)

	// Save image to file
	if err := os.WriteFile(imagePath, imageBytes, 0644); err != nil {
		return nil, fmt.Errorf("failed to save image: %w", err)
	}

	fmt.Printf("✅ Background image saved to: %s\n", imagePath)

	return &BackgroundImageResult{
		ImagePath: imagePath,
	}, nil
}

// ConvertToContentItem converts enriched news content to a full ContentItem
func ConvertToContentItem(
	article AiArticleParameters,
	enriched *EnrichedNewsContent,
	contentID string,
	audioPath string,
	videoPath string,
	avatarID string,
	videoDuration float64,
) metadata.ContentItem {
	now := time.Now()

	// Parse published date if available
	var publishedAt time.Time
	// Note: article doesn't have PublishedAt in current struct, using now as fallback
	publishedAt = now

	// Count words in summary (rough estimate)
	wordCount := len(strings.Fields(enriched.Summary))

	// Estimate duration from word count (average speaking rate: 150 words/min = 2.5 words/sec)
	estimatedDuration := int(float64(wordCount) / 2.5)

	return metadata.ContentItem{
		ID:        contentID,
		CreatedAt: now,
		Source: metadata.SourceInfo{
			URL:         article.ArticleUrl,
			Title:       article.ArticleTitle,
			Author:      "", // Not available in current article struct
			PublishedAt: publishedAt,
			SourceName:  extractDomain(article.ArticleUrl),
		},
		Content: metadata.ContentInfo{
			Summary:               enriched.Summary,
			WordCount:             wordCount,
			EstimatedDurationSecs: estimatedDuration,
		},
		Media: metadata.MediaInfo{
			AudioPath:       audioPath,
			VideoPath:       videoPath,
			ThumbnailPath:   nil,
			DurationSeconds: videoDuration,
			Resolution:      "1280x720",
			AvatarID:        avatarID,
		},
		SEO: enriched.Metadata.SEO,
		Platforms: metadata.PlatformMetadata{
			YouTube: metadata.YouTubeMetadata{
				Title:           enriched.Metadata.Platforms.YouTube.Title,
				Description:     enriched.Metadata.Platforms.YouTube.Description,
				Tags:            enriched.Metadata.Platforms.YouTube.Tags,
				CategoryID:      "25", // News & Politics
				DefaultLanguage: "en",
				PrivacyStatus:   "public",
				Timestamps:      enriched.Metadata.Platforms.YouTube.Timestamps,
			},
			TikTok: metadata.TikTokMetadata{
				Caption:       enriched.Metadata.Platforms.TikTok.Caption,
				Hashtags:      enriched.Metadata.Platforms.TikTok.Hashtags,
				PrivacyLevel:  "public",
				DuetEnabled:   true,
				StitchEnabled: true,
			},
			Instagram: metadata.InstagramMetadata{
				Caption:       enriched.Metadata.Platforms.Instagram.Caption,
				Hashtags:      enriched.Metadata.Platforms.Instagram.Hashtags,
				Location:      nil,
				Collaborators: []string{},
			},
			Twitter: metadata.TwitterMetadata{
				Tweet:         enriched.Metadata.Platforms.Twitter.Tweet,
				Hashtags:      enriched.Metadata.Platforms.Twitter.Hashtags,
				ReplySettings: "everyone",
			},
			Facebook: metadata.FacebookMetadata{
				Message:         enriched.Metadata.Platforms.Facebook.Message,
				LinkDescription: enriched.Metadata.Platforms.Facebook.LinkDescription,
			},
			LinkedIn: metadata.LinkedInMetadata{
				PostText: enriched.Metadata.Platforms.LinkedIn.PostText,
				Hashtags: enriched.Metadata.Platforms.LinkedIn.Hashtags,
			},
		},
		Status: metadata.PostingStatus{
			YouTube:   metadata.PlatformStatus{Posted: false},
			TikTok:    metadata.PlatformStatus{Posted: false},
			Instagram: metadata.PlatformStatus{Posted: false},
			Twitter:   metadata.PlatformStatus{Posted: false},
			Facebook:  metadata.PlatformStatus{Posted: false},
			LinkedIn:  metadata.PlatformStatus{Posted: false},
		},
		Analytics: metadata.AnalyticsInfo{},
	}
}

// Helper function to extract domain from URL
func extractDomain(url string) string {
	// Simple domain extraction (could be improved)
	parts := strings.Split(url, "/")
	if len(parts) >= 3 {
		domain := parts[2]
		// Remove www. prefix
		domain = strings.TrimPrefix(domain, "www.")
		return domain
	}
	return "unknown"
}

// Helper function for min
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

