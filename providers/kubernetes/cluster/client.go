// SPDX-License-Identifier: Apache-2.0

package cluster

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/json"
)

// Client reads the few core objects that importers need. The generated client
// registers every type of every Kubernetes API, and each release binary would
// have to contain them all with their encoders.
type Client struct{ rest rest.Interface }

// Only a Status in an error needs a decoder: read decodes all other responses.
func newRESTClient(config rest.Config, httpClient *http.Client) (rest.Interface, error) {
	scheme := runtime.NewScheme()
	metav1.AddToGroupVersion(scheme, schema.GroupVersion{Version: "v1"})
	config.NegotiatedSerializer = serializer.NewCodecFactory(scheme).WithoutConversion()
	if config.UserAgent == "" {
		config.UserAgent = rest.DefaultKubernetesUserAgent()
	}
	return rest.UnversionedRESTClientForConfigAndClient(&config, httpClient)
}

func NewClient(config *rest.Config) (*Client, error) {
	httpClient, err := rest.HTTPClientFor(config)
	if err != nil {
		return nil, err
	}
	return NewClientForHTTP(config, httpClient)
}

func NewClientForHTTP(config *rest.Config, httpClient *http.Client) (*Client, error) {
	core := *config
	core.APIPath, core.GroupVersion = "/api", &schema.GroupVersion{Version: "v1"}
	client, err := newRESTClient(core, httpClient)
	return &Client{client}, err
}

// Value is an entry of a ConfigMap or, decoded from base64, of a Secret.
type Value interface{ string | []byte }

// Object is a core object without the fields that no importer reads.
type Object[V Value] struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Data              map[string]V `json:"data"`
	Spec              struct {
		Taints []Taint `json:"taints"`
	} `json:"spec"`
}

type Taint struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Effect string `json:"effect"`
}

type ObjectList[V Value] struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata"`
	Items           []Object[V] `json:"items"`
}

// List reads one page of a core resource, in all namespaces if there is none.
func List[V Value](ctx context.Context, c *Client, namespace, resource string, opts metav1.ListOptions) (*ObjectList[V], error) {
	page := &ObjectList[V]{}
	request := c.rest.Get().
		NamespaceIfScoped(namespace, namespace != "").Resource(resource).
		SpecificallyVersionedParams(&opts, metav1.ParameterCodec, schema.GroupVersion{Version: "v1"})
	if err := read(ctx, request, page, "List"); err != nil {
		return nil, err
	}
	return page, nil
}

func (c *Client) namespace(ctx context.Context, name string) (*Object[string], error) {
	object := &Object[string]{}
	return object, read(ctx, c.rest.Get().Resource("namespaces").Name(name), object, "Namespace")
}

func read(ctx context.Context, request *rest.Request, into typed, kind string) error {
	result := request.Do(ctx)
	// Unlike Raw, Error also understands a Status in the response.
	if err := result.Error(); err != nil {
		return err
	}
	body, err := result.Raw()
	if err != nil {
		return err
	}
	return decode(body, into, kind)
}

type typed interface{ GetObjectKind() schema.ObjectKind }

// decode rejects a successful response with another object, such as an error
// from a proxy. It would look like an empty list. A kind can be missing.
func decode(body []byte, into typed, kind string) error {
	if err := json.UnmarshalCaseSensitivePreserveInts(body, into); err != nil {
		return err
	}
	switch got := into.GetObjectKind().GroupVersionKind().Kind; {
	case got == "" || strings.HasSuffix(got, kind):
		return nil
	case got == "Status":
		var status metav1.Status
		if err := json.UnmarshalCaseSensitivePreserveInts(body, &status); err != nil {
			return err
		}
		return apierrors.FromObject(&status)
	default:
		return fmt.Errorf("got a Kubernetes object of kind %q instead of %s", got, kind)
	}
}

func (o *Object[V]) DeepCopyObject() runtime.Object {
	out := *o
	o.DeepCopyInto(&out.ObjectMeta)
	out.Spec.Taints = slices.Clone(o.Spec.Taints)
	if o.Data != nil {
		out.Data = make(map[string]V, len(o.Data))
		for key, value := range o.Data {
			out.Data[key] = V(slices.Clone([]byte(value)))
		}
	}
	return &out
}

func (l *ObjectList[V]) DeepCopyObject() runtime.Object {
	out := *l
	l.DeepCopyInto(&out.ListMeta)
	out.Items = make([]Object[V], len(l.Items))
	for i := range l.Items {
		out.Items[i] = *l.Items[i].DeepCopyObject().(*Object[V])
	}
	return &out
}
