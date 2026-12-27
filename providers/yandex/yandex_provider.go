// SPDX-License-Identifier: Apache-2.0

package yandex

import (
	"errors"
	"os"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/terraformutils"
)

const KeyToken = "token"
const KeyFolderID = "folder_id"
const KeySaKeyFileOrContent = "sa_key_or_content"

type YandexProvider struct { //nolint
	terraformutils.Provider
	token              string
	saKeyFileOrContent string
	folderID           string
}

// Recognize the IAM format already used for discovery. Leave verification
// of the signature and expiry to Yandex Cloud.
var iamTokenFormat = lazyregexp.New(`^t1\.[A-Za-z0-9_-]+={0,2}\.[A-Za-z0-9_-]+={0,2}$`)

func validateCredentials(token, key string) error {
	if token != "" && key != "" {
		return errors.New("set only one of YC_TOKEN and YC_SERVICE_ACCOUNT_KEY_FILE")
	}
	if token != "" && !iamTokenFormat.MatchString(token) {
		return errors.New("YC_TOKEN must be an IAM token (run `yc iam create-token`); OAuth tokens are no longer supported")
	}
	return nil
}

func (p *YandexProvider) Init(args []string) error {
	p.token = ""
	p.saKeyFileOrContent = ""
	p.folderID = ""

	folderID := ""

	if len(args) > 0 && args[0] != "" {
		//  first args is target folder ID
		folderID = args[0]
	} else if envFolderID := os.Getenv("YC_FOLDER_ID"); envFolderID != "" {
		folderID = envFolderID
	} else {
		return errors.New("set YC_FOLDER_ID env var")
	}
	// Validate before the Terraform provider reads the same environment.
	token := os.Getenv("YC_TOKEN")
	saKeyFileOrContent := os.Getenv("YC_SERVICE_ACCOUNT_KEY_FILE")
	if err := validateCredentials(token, saKeyFileOrContent); err != nil {
		return err
	}
	p.token = token
	p.saKeyFileOrContent = saKeyFileOrContent
	p.folderID = folderID

	return nil
}

func (p *YandexProvider) GetName() string {
	return "yandex"
}

func (p *YandexProvider) GetProviderData(_ ...string) map[string]interface{} {
	return map[string]interface{}{}
}

func (YandexProvider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{}
}

func (p *YandexProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return map[string]terraformutils.ServiceGenerator{
		"disk":     &DiskGenerator{},
		"instance": &InstanceGenerator{},
		"network":  &NetworkGenerator{},
		"subnet":   &SubnetGenerator{},
	}
}

func (p *YandexProvider) InitService(serviceName string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		return errors.New("yandex: " + serviceName + " not supported service")
	}
	p.Service.SetArgs(map[string]interface{}{
		KeyFolderID:           p.folderID,
		KeyToken:              p.token,
		KeySaKeyFileOrContent: p.saKeyFileOrContent,
	})
	return nil
}
