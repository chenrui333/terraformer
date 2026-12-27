// SPDX-License-Identifier: Apache-2.0

package yandex

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/mitchellh/go-homedir"
	ycsdk "github.com/yandex-cloud/go-sdk/v2"
	"github.com/yandex-cloud/go-sdk/v2/credentials"
	"github.com/yandex-cloud/go-sdk/v2/pkg/iamkey"
	"github.com/yandex-cloud/go-sdk/v2/pkg/options"
)

type YandexService struct { //nolint
	terraformutils.Service
}

func (y *YandexService) InitSDK() (*ycsdk.SDK, error) {
	token := y.Args[KeyToken].(string)
	saKeyOrContent := y.Args[KeySaKeyFileOrContent].(string)
	if err := validateCredentials(token, saKeyOrContent); err != nil {
		return nil, err
	}
	if saKeyOrContent != "" {
		serviceAccountKey, err := serviceAccountCredentials(saKeyOrContent)
		if err != nil {
			return nil, err
		}
		return ycsdk.Build(context.Background(), options.WithCredentials(serviceAccountKey))
	}

	if token != "" {
		return ycsdk.Build(context.Background(), options.WithCredentials(credentials.IAMToken(token)))
	}

	if sa := credentials.InstanceServiceAccount(); checkServiceAccountAvailable(context.Background(), sa) {
		return ycsdk.Build(context.Background(), options.WithCredentials(sa))
	}

	return nil, errors.New("set YC_TOKEN to an IAM token, set YC_SERVICE_ACCOUNT_KEY_FILE, or attach a service account to the compute instance")
}

func serviceAccountCredentials(value string) (credentials.ExchangeableCredentials, error) {
	// File and protobuf errors may echo the supplied path or key material.
	contents, err := pathOrContents(value)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, errors.New("YC_SERVICE_ACCOUNT_KEY_FILE does not exist")
	case errors.Is(err, os.ErrPermission):
		return nil, errors.New("permission denied reading YC_SERVICE_ACCOUNT_KEY_FILE")
	case err != nil:
		return nil, errors.New("cannot read YC_SERVICE_ACCOUNT_KEY_FILE; check that it is a regular file")
	}

	key, err := iamkey.ReadFromJSONBytes(contents)
	if err != nil {
		return nil, errors.New("YC_SERVICE_ACCOUNT_KEY_FILE must contain a JSON key or point to a readable key file")
	}
	creds, err := credentials.ServiceAccountKey(key)
	if err != nil {
		return nil, errors.New("YC_SERVICE_ACCOUNT_KEY_FILE must be an authorized key for a service account")
	}
	return creds, nil
}

func pathOrContents(value string) ([]byte, error) {
	path, err := homedir.Expand(value)
	if err != nil {
		return nil, err
	}
	// A valid filename can start with '{'. Prefer existing files, even for
	// JSON-shaped names. Inline keys often exceed the OS filename limit.
	info, err := os.Stat(path)
	if err != nil {
		trimmed := strings.TrimSpace(value)
		if !errors.Is(err, os.ErrPermission) && strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
			return []byte(trimmed), nil
		}
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	return os.ReadFile(path)
}

func checkServiceAccountAvailable(ctx context.Context, sa credentials.NonExchangeableCredentials) bool {
	dialer := net.Dialer{Timeout: 50 * time.Millisecond}
	conn, err := dialer.Dial("tcp", net.JoinHostPort(credentials.InstanceMetadataAddr, "80"))
	if err != nil {
		return false
	}
	_ = conn.Close()
	//listcheck:allow error another credential is used without a metadata server
	_, err = sa.IAMToken(ctx)
	return err == nil
}
