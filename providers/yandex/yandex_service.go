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
		// The key can be inline JSON. File and protobuf errors can echo input.
		contents, err := pathOrContents(saKeyOrContent)
		if err != nil {
			return nil, errors.New("cannot read YC_SERVICE_ACCOUNT_KEY_FILE")
		}
		key, err := iamkey.ReadFromJSONBytes(contents)
		if err != nil {
			return nil, errors.New("YC_SERVICE_ACCOUNT_KEY_FILE must contain a JSON key or point to a readable key file")
		}
		serviceAccountKey, err := credentials.ServiceAccountKey(key)
		if err != nil {
			return nil, errors.New("YC_SERVICE_ACCOUNT_KEY_FILE must be an authorized key for a service account")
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

func pathOrContents(value string) ([]byte, error) {
	if strings.HasPrefix(strings.TrimSpace(value), "{") {
		return []byte(value), nil
	}
	path, err := homedir.Expand(value)
	if err != nil {
		return nil, err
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
	_, err = sa.IAMToken(ctx)
	return err == nil
}
