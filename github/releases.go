package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/google/go-github/v93/github"
	"golang.org/x/oauth2"
)

type ReleaseInfo struct {
	TagName     string
	PublishedAt time.Time
	Body        string
	HTMLURL     string
	Prerelease  bool
	Assets      []ReleaseAsset
}

type ReleaseAsset struct {
	Name          string
	DownloadURL   string
	Size          int
	DownloadCount int
}

type ReleasesClient struct {
	client *github.Client
	owner  string
	repo   string

	mu                   sync.Mutex
	all, latest, nightly releaseCache
}

const releaseCacheTTL = 5 * time.Minute

// releaseCache is guarded by ReleasesClient.mu. An empty list is a valid result.
type releaseCache struct {
	releases  []*ReleaseInfo
	fetchedAt time.Time
}

func (r *ReleasesClient) load(cache *releaseCache) ([]*ReleaseInfo, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cache.fetchedAt.IsZero() || time.Since(cache.fetchedAt) >= releaseCacheTTL {
		return nil, false
	}
	return cloneReleases(cache.releases), true
}

func (r *ReleasesClient) store(cache *releaseCache, releases ...*ReleaseInfo) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cache.releases, cache.fetchedAt = cloneReleases(releases), time.Now()
}

func NewReleasesClient(token, owner, repo string) (*ReleasesClient, error) {
	ts := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token})
	tc := oauth2.NewClient(context.Background(), ts)
	tc.Timeout = 15 * time.Second
	tc.CheckRedirect = sameOriginRedirect
	tc.Transport = boundedGitHubTransport{base: tc.Transport}
	client, err := github.NewClient(github.WithHTTPClient(tc))
	if err != nil {
		return nil, fmt.Errorf("creating GitHub releases client: %w", err)
	}
	return &ReleasesClient{client: client, owner: owner, repo: repo}, nil
}

// fetchPublic calls fetch only for a public repository and retries without the
// token when GitHub rejects it.
func fetchPublic[T any](ctx context.Context, r *ReleasesClient, fetch func(*github.RepositoriesService) (T, *github.Response, error)) (result T, err error) {
	client, err := publicRepositoryClient(ctx, r.client, r.owner, r.repo)
	if err != nil {
		return result, err
	}
	result, _, err = fetch(client.Repositories)
	if isForbiddenGitHubError(err) {
		if client, err = newPublicGitHubClient(); err != nil {
			return result, err
		}
		result, _, err = fetch(client.Repositories)
	}
	return result, err
}

func (r *ReleasesClient) FetchReleases(ctx context.Context) ([]*ReleaseInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cached, ok := r.load(&r.all); ok {
		return cached, nil
	}
	releases, err := fetchPublic(ctx, r, func(api *github.RepositoriesService) ([]*github.RepositoryRelease, *github.Response, error) {
		return api.ListReleases(ctx, r.owner, r.repo, &github.ListOptions{PerPage: 50})
	})
	if err != nil {
		return nil, fmt.Errorf("fetching releases: %w", err)
	}
	infos := make([]*ReleaseInfo, 0, len(releases))
	for _, release := range releases {
		// A token with push access also lists unpublished drafts.
		if !release.GetDraft() {
			infos = append(infos, releaseInfo(release))
		}
	}
	r.store(&r.all, infos...)
	return infos, nil
}

func releaseInfo(release *github.RepositoryRelease) *ReleaseInfo {
	info := &ReleaseInfo{
		TagName: release.GetTagName(), PublishedAt: release.GetPublishedAt().Time,
		Body: release.GetBody(), HTMLURL: release.GetHTMLURL(), Prerelease: release.GetPrerelease(),
	}
	for _, asset := range release.Assets {
		info.Assets = append(info.Assets, ReleaseAsset{
			Name: asset.GetName(), DownloadURL: asset.GetBrowserDownloadURL(),
			Size: asset.GetSize(), DownloadCount: asset.GetDownloadCount(),
		})
	}
	return info
}

func publicRepositoryClient(ctx context.Context, client *github.Client, owner, repo string) (*github.Client, error) {
	repository, _, err := client.Repositories.Get(ctx, owner, repo)
	if isForbiddenGitHubError(err) {
		client, err = newPublicGitHubClient()
		if err != nil {
			return nil, err
		}
		repository, _, err = client.Repositories.Get(ctx, owner, repo)
	}
	if err != nil {
		return nil, fmt.Errorf("checking repository visibility: %w", err)
	}
	if repository.GetPrivate() {
		return nil, fmt.Errorf("private repository details are not allowed")
	}
	return client, nil
}

func cloneReleases(releases []*ReleaseInfo) []*ReleaseInfo {
	result := make([]*ReleaseInfo, len(releases))
	for i, release := range releases {
		copy := *release
		copy.Assets = slices.Clone(release.Assets)
		result[i] = &copy
	}
	return result
}

func isForbiddenGitHubError(err error) bool {
	var responseError *github.ErrorResponse
	if !errors.As(err, &responseError) || responseError.Response == nil {
		return false
	}
	return responseError.Response.StatusCode == http.StatusUnauthorized || responseError.Response.StatusCode == http.StatusForbidden
}

type boundedGitHubTransport struct {
	base http.RoundTripper
}

func (t boundedGitHubTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	response, err := t.base.RoundTrip(req)
	if err == nil {
		response.Body = http.MaxBytesReader(nil, response.Body, 8<<20)
	}
	return response, err
}

func newPublicGitHubClient() (*github.Client, error) {
	return github.NewClient(github.WithHTTPClient(&http.Client{
		Timeout: 15 * time.Second, CheckRedirect: sameOriginRedirect,
		Transport: boundedGitHubTransport{base: http.DefaultTransport},
	}))
}

func (r *ReleasesClient) GetRelease(ctx context.Context, tag string) (*ReleaseInfo, error) {
	if tag == "latest" || tag == "" {
		return r.getLatestRelease(ctx)
	}
	releases, err := r.FetchReleases(ctx)
	if err != nil {
		return nil, err
	}

	for _, rel := range releases {
		if rel.TagName == tag {
			return rel, nil
		}
	}
	return nil, nil
}

func (r *ReleasesClient) getLatestRelease(ctx context.Context) (*ReleaseInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cached, ok := r.load(&r.latest); ok {
		return firstRelease(cached), nil
	}
	release, err := fetchPublic(ctx, r, func(api *github.RepositoriesService) (*github.RepositoryRelease, *github.Response, error) {
		return api.GetLatestRelease(ctx, r.owner, r.repo)
	})
	if isMissingGitHubError(err) {
		r.store(&r.latest)
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("fetching latest release: %w", err)
	}
	if release == nil || release.GetDraft() || release.GetPrerelease() || release.GetTagName() == "" {
		return nil, fmt.Errorf("latest stable release could not be verified")
	}
	info := releaseInfo(release)
	r.store(&r.latest, info)
	return info, nil
}

// GetNightly resolves the rolling tag directly even when it is outside the release listing.
func (r *ReleasesClient) GetNightly(ctx context.Context) (*ReleaseInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cached, ok := r.load(&r.nightly); ok {
		return firstRelease(cached), nil
	}
	release, err := fetchPublic(ctx, r, func(api *github.RepositoriesService) (*github.RepositoryRelease, *github.Response, error) {
		return api.GetReleaseByTag(ctx, r.owner, r.repo, "nightly")
	})
	if isMissingGitHubError(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("fetching nightly release: %w", err)
	}
	if release.GetDraft() || release.GetTagName() != "nightly" || !release.GetPrerelease() {
		return nil, fmt.Errorf("nightly tag is not a published prerelease")
	}
	release.Assets = slices.DeleteFunc(release.Assets, func(asset *github.ReleaseAsset) bool {
		return asset.GetState() != "uploaded"
	})
	info := releaseInfo(release)
	r.store(&r.nightly, info)
	return info, nil
}

func firstRelease(releases []*ReleaseInfo) *ReleaseInfo {
	if len(releases) == 0 {
		return nil
	}
	return releases[0]
}

func isMissingGitHubError(err error) bool {
	var responseError *github.ErrorResponse
	return errors.As(err, &responseError) && responseError.Response != nil && responseError.Response.StatusCode == http.StatusNotFound
}
