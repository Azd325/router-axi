package tr064

import (
	"context"
	"errors"
	"net/http"
)

// The audit rates each setting on its own read, so a refusal or a missing
// service costs only the checks that read it. The account and exposure
// commands instead fail as a whole.

// EndsReading reports a failure that further reads would only repeat: a
// rejected login, or an unreachable router before any read succeeded.
func EndsReading(err error, succeeded bool) bool {
	var failure *Error
	return errors.As(err, &failure) && (failure.Kind == "auth" || failure.Kind == "network" && !succeeded)
}

type AccountPosture struct {
	DefaultPasswordActive *bool
	AnonymousLoginEnabled *bool
	SecondFactorEnabled   *bool
}

const (
	PostureDefaultPassword = "default_password"
	PostureAnonymousLogin  = "anonymous_login"
	PostureSecondFactor    = "second_factor"
)

// AccountPosture reads the login settings without reading the current user.
// The map holds the failed reads; the error is a failure that precedes them all.
func (c *Client) AccountPosture(ctx context.Context) (AccountPosture, map[string]error, error) {
	client := *c
	httpClient := *c.http
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("account inspection refuses redirects") }
	client.http = &httpClient
	client.services, client.allServices, client.digestChallenge = nil, nil, nil
	if err := client.discover(ctx); err != nil {
		return AccountPosture{}, nil, accountError(err)
	}
	var result AccountPosture
	failures := map[string]error{}
	succeeded := false
	var ended error
	for _, part := range []struct {
		key, prefix, action, field string
		optional                   bool
		value                      func(soapValues) string
		target                     **bool
	}{
		{PostureDefaultPassword, accountSecurityPrefix, "GetInfo", "default password state", true, func(v soapValues) string { return v.DefaultPasswordActive }, &result.DefaultPasswordActive},
		{PostureAnonymousLogin, accountSecurityPrefix, "X_AVM-DE_GetAnonymousLogin", "anonymous login state", false, func(v soapValues) string { return v.AnonymousLoginEnabled }, &result.AnonymousLoginEnabled},
		{PostureSecondFactor, accountAuthPrefix, "GetInfo", "second-factor state", false, func(v soapValues) string { return v.Enabled }, &result.SecondFactorEnabled},
	} {
		if ended != nil {
			failures[part.key] = ended
			continue
		}
		svc, err := client.accountService(ctx, part.prefix, []string{part.action})
		var values soapValues
		if err == nil {
			if values, err = client.actionOnService(ctx, svc, part.action); err != nil {
				err = accountError(err)
			}
		}
		if err != nil {
			failures[part.key] = err
			if EndsReading(err, succeeded) {
				ended = err
			}
			continue
		}
		succeeded = true
		parsed, err := accountBool(part.value(values), part.field, part.optional)
		if err != nil {
			failures[part.key] = err
			continue
		}
		*part.target = parsed
	}
	return result, failures, nil
}

// WPSStatus reads the WPS status of one radio. Unlike WiFiDetail it keeps the
// reason when the read is unavailable.
func (c *Client) WPSStatus(ctx context.Context, instance uint64) (*string, error) {
	services, err := c.wlanServices(ctx)
	if err != nil {
		return nil, wifiDetailError(err)
	}
	target, err := selectWLANService(services, instance, "wifi detail")
	if err != nil {
		return nil, err
	}
	actions, err := c.wlanReadActions(ctx, target)
	if err != nil {
		return nil, err
	}
	if !actions["X_AVM-DE_GetWPSInfo"] {
		return nil, &Error{Kind: "unsupported", Operation: "wifi detail", Message: "router does not advertise WLANConfiguration:X_AVM-DE_GetWPSInfo"}
	}
	values, err := c.actionOnService(ctx, target, "X_AVM-DE_GetWPSInfo")
	if err != nil {
		return nil, wifiDetailError(err)
	}
	return optionalWiFiEnum(values.WPSStatus, "off", "inactive", "active", "success", "err_common", "err_timeout", "err_reconfig", "err_internal", "err_abort"), nil
}
