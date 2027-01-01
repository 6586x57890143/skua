package fix

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// Profile is an x account, its text already safe to show in Discord.
type Profile struct {
	Name, Handle, URL, Bio, Followers, Avatar, Banner string
}

// ErrNoAccount is an account x doesn't have, or has suspended.
var ErrNoAccount = errors.New("fix: no such x account")

var xHandle = regexp.MustCompile(`^(?i)(?:@|(?:https://)?(?:www\.)?(?:x|twitter)\.com/)?([a-z0-9_]{1,15})/?$`)

// XHandle reads an x account the way people paste one: name, @name or its
// address. It comes back lowercase, as x ignores case.
func XHandle(s string) (string, bool) {
	m := xHandle.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return "", false
	}
	return strings.ToLower(m[1]), true
}

// vxAPI is asked for an account FxTwitter won't give. FxTwitter says not
// found to business and government accounts that are there (github, nasa,
// 2026-12-31); this one has them, without a banner.
const vxAPI = "https://api.vxtwitter.com"

type xUser struct {
	Name        string `json:"name"`
	ScreenName  string `json:"screen_name"`
	Description string `json:"description"`
	Followers   uint64 `json:"followers"`
	Avatar      string `json:"avatar_url"`
	Banner      string `json:"banner_url"`
}

// xUser asks both services in turn. It's ErrNoAccount only once the second
// has said so too.
func (a *API) xUser(ctx context.Context, handle string) (xUser, error) {
	var fx struct {
		User *xUser `json:"user"`
	}
	first := a.get(ctx, a.cfg.Twitter+"/"+handle, &fx)
	if first == nil && fx.User != nil {
		return *fx.User, nil
	}
	var vx struct {
		xUser
		Count uint64 `json:"followers_count"`
		Image string `json:"profile_image_url"`
	}
	err := a.get(ctx, vxAPI+"/"+handle, &vx)
	if f, ok := errors.AsType[*metadataFailure](err); ok && f.status == http.StatusNotFound || err == nil && vx.ScreenName == "" {
		return xUser{}, ErrNoAccount
	}
	if err != nil {
		return xUser{}, errors.Join(first, err)
	}
	u := vx.xUser
	u.Followers, u.Avatar = vx.Count, vx.Image
	return u, nil
}

// Profile is handle's account on x.
func (a *API) Profile(ctx context.Context, handle string) (Profile, error) {
	handle, ok := XHandle(handle)
	if !ok {
		return Profile{}, ErrNoAccount
	}
	u, err := a.xUser(ctx, handle)
	if err != nil {
		return Profile{}, err
	}
	if shown, ok := XHandle(u.ScreenName); ok && shown == handle {
		handle = u.ScreenName // in the case its owner writes it
	}
	name := clean(strings.Join(strings.Fields(u.Name), " "), 100)
	if name == "" {
		name = clean(handle, 100)
	}
	return Profile{
		Name: name, Handle: clean(handle, 100), URL: "https://x.com/" + handle,
		Bio:       sourceText(u.Description, 600),
		Followers: compactCount(strconv.FormatUint(u.Followers, 10)),
		// x names its picture sizes in the address; _normal is 48 pixels.
		Avatar: remoteURL(strings.Replace(u.Avatar, "_normal.", "_400x400.", 1)),
		Banner: remoteURL(u.Banner),
	}, nil
}
