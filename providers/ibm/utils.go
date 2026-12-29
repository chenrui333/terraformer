// SPDX-License-Identifier: Apache-2.0

//nolint:staticcheck // lint triage: legacy provider/API/security baseline is tracked in #175.
package ibm

import (
	"fmt"
	gohttp "net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	bluemix "github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/authentication"
	"github.com/IBM-Cloud/bluemix-go/http"
	"github.com/IBM-Cloud/bluemix-go/models"
	"github.com/IBM-Cloud/bluemix-go/rest"
	"github.com/IBM-Cloud/bluemix-go/session"
	"github.com/golang-jwt/jwt/v5"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// UserConfig ...
type UserConfig struct {
	userID      string
	userEmail   string
	userAccount string
	cloudName   string `default:"bluemix"`
	cloudType   string `default:"public"`
	generation  int    `default:"2"`
}

// EnvFallBack ...
func envFallBack(envs []string, defaultValue string) string {
	for _, k := range envs {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return defaultValue
}

// checkEndpointNames refuses variables that the provider plugin does not read.
// Discovery and refresh must use the same endpoint.
func checkEndpointNames(resources []string) error {
	for _, variable := range []struct {
		old, name string
		usedBy    func(service string) bool
	}{
		{"IBMCLOUD_IS_API_ENDPOINT", "IBMCLOUD_IS_NG_API_ENDPOINT", func(service string) bool {
			return strings.HasPrefix(service, "ibm_is_") || service == "ibm_vpe_gateway" || service == "ibm_satellite_data_plane"
		}},
		{"IBMCLOUD_IAMPAP_API_ENDPOINT", "IBMCLOUD_IAM_API_ENDPOINT", func(service string) bool { return service == "ibm_iam" }},
		{"CD_TOOLCHAIN_URL", "IBMCLOUD_TOOLCHAIN_ENDPOINT", func(service string) bool { return service == "ibm_cd_toolchain" }},
		{"CD_TEKTON_PIPELINE_URL", "IBMCLOUD_TEKTON_PIPELINE_ENDPOINT", func(service string) bool { return service == "ibm_cd_toolchain" }},
	} {
		used := slices.Contains(resources, "*") || slices.ContainsFunc(resources, variable.usedBy)
		if used && os.Getenv(variable.old) != "" && os.Getenv(variable.name) == "" {
			return importreport.Guidance("the IBM Cloud provider does not read " + variable.old + "; set " + variable.name + " instead")
		}
	}
	return nil
}

// useRegion selects the endpoint of a client like the provider plugin: the
// variable wins over the region, which has to be one that the SDK knows. The
// plugin does not use an endpoint from the configuration of the SDK.
func useRegion(client interface {
	SetServiceURL(url string) error
}, variable, region string, lookup func(string) (string, error)) error {
	url := os.Getenv(variable)
	if url == "" {
		var err error
		if url, err = lookup(region); err != nil {
			return fmt.Errorf("%w; set %s", err, variable)
		}
	}
	return client.SetServiceURL(url)
}

func fetchUserDetails(sess *session.Session, generation int) (*UserConfig, error) {
	config := sess.Config
	user := UserConfig{}
	var bluemixToken string

	if strings.HasPrefix(config.IAMAccessToken, "Bearer") {
		bluemixToken = config.IAMAccessToken[7:len(config.IAMAccessToken)]
	} else {
		bluemixToken = config.IAMAccessToken
	}

	token, err := jwt.Parse(bluemixToken, func(_ *jwt.Token) (interface{}, error) {
		return "", nil
	})
	// TODO validate with key
	if err != nil && !strings.Contains(err.Error(), "key is of invalid type") {
		return &user, err
	}
	claims := token.Claims.(jwt.MapClaims)
	if email, ok := claims["email"]; ok {
		user.userEmail = email.(string)
	}
	user.userID = claims["id"].(string)
	user.userAccount = claims["account"].(map[string]interface{})["bss"].(string)
	iss := claims["iss"].(string)
	if strings.Contains(iss, "https://iam.cloud.ibm.com") {
		user.cloudName = "bluemix"
	} else {
		user.cloudName = "staging"
	}
	user.cloudType = "public"

	user.generation = generation
	return &user, nil
}

func authenticateAPIKey(sess *session.Session) error {
	config := sess.Config
	tokenRefresher, err := authentication.NewIAMAuthRepository(config, &rest.Client{
		DefaultHeader: gohttp.Header{
			"User-Agent": []string{http.UserAgent()},
		},
	})
	if err != nil {
		return err
	}
	return tokenRefresher.AuthenticateAPIKey(config.BluemixAPIKey)
}

func GetResourceGroupID(apiKey, name, region string) (string, error) {
	bmxConfig := &bluemix.Config{
		BluemixAPIKey: apiKey,
		Region:        region,
	}

	sess, err := session.New(bmxConfig)
	if err != nil {
		return "", err
	}

	err = authenticateAPIKey(sess)
	if err != nil {
		return "", err
	}

	generation := envFallBack([]string{"Generation"}, "2")
	gen, err := strconv.Atoi(generation)
	if err != nil {
		return "", err
	}

	userInfo, err := fetchUserDetails(sess, gen)
	if err != nil {
		return "", err
	}

	client, err := inventoryClient(sess, bluemix.ResourceManagementService, sess.Config.EndpointLocator.ResourceManagementEndpoint)
	if err != nil {
		return "", err
	}
	groups, err := resourcePages(client, "/v2/resource_groups", url.Values{"account_id": {userInfo.userAccount}}, func(group *models.ResourceGroupv2) *string { return &group.ID })
	if err != nil {
		return "", err
	}
	for _, group := range groups {
		if group.Name == name {
			return group.ID, nil
		}
	}
	return "", fmt.Errorf("Unable to get ID of resource group")
}

func GetVPCEndPoint(region string) string {
	isURL := fmt.Sprintf("https://%s.iaas.cloud.ibm.com/v1", region)
	return envFallBack([]string{"IBMCLOUD_IS_NG_API_ENDPOINT"}, isURL)
}

func GetAuthEndPoint() string {
	iamURL := "https://iam.cloud.ibm.com/identity/token"
	iamAPIEndPoint := os.Getenv("IBMCLOUD_IAM_API_ENDPOINT")
	if iamAPIEndPoint != "" {
		iamURL = fmt.Sprintf("%s/%s", iamAPIEndPoint, "identity/token")
	}

	return iamURL
}
