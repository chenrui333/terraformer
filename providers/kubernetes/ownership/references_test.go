// SPDX-License-Identifier: Apache-2.0

package ownership

import (
	"slices"
	"testing"
)

func TestOfflineDependencies(t *testing.T) {
	for _, tc := range []struct {
		object string
		want   []string
	}{
		{`{"apiVersion":"batch/v1","kind":"CronJob","metadata":{"namespace":"job"},"spec":{"jobTemplate":{"spec":{"template":{"spec":{"serviceAccountName":"runner","imagePullSecrets":[{"name":"pull"}],"initContainers":[{"envFrom":[{"secretRef":{"name":"env"}}]}],"containers":[{"env":[{"valueFrom":{"configMapKeyRef":{"name":"cfg","key":"canary"}}},{"value":"canary"}]}],"volumes":[{"persistentVolumeClaim":{"claimName":"data"}},{"projected":{"sources":[{"secret":{"name":"mount"}},{"configMap":{"name":"cfg"}}]}}]}}}}}}`, []string{"config-map:job:cfg", "pvc:job:data", "secret:job:env", "secret:job:mount", "secret:job:pull", "service-account:job:runner"}},
		{`{"apiVersion":"v1","kind":"PersistentVolume","spec":{"claimRef":{"namespace":"db","name":"data"},"storageClassName":"gp","csi":{"driver":"ebs.csi.aws.com","volumeHandle":"vol-0123456789abcdef0","volumeAttributes":{"foo":"canary"}}}}`, []string{"ebs-volume:vol-0123456789abcdef0", "pvc:db:data", "storage-class:gp"}},
		{`{"apiVersion":"v1","kind":"PersistentVolumeClaim","spec":{"volumeName":"data","storageClassName":"gp"}}`, []string{"pv:data", "storage-class:gp"}},
		{`{"apiVersion":"storage.k8s.io/v1","kind":"StorageClass","provisioner":"ebs.csi.aws.com","parameters":{"credentials":"canary"}}`, []string{"provisioner:ebs.csi.aws.com"}},
		{`{"apiVersion":"gateway.networking.k8s.io/v1","kind":"Gateway","metadata":{"namespace":"edge"},"spec":{"listeners":[{"tls":{"certificateRefs":[{"namespace":"tls","name":"cert"},{"group":"other","name":"canary"}]}}],"infrastructure":{"parametersRef":{"group":"gateway.k8s.aws","kind":"LoadBalancerConfiguration","name":"lb"}}}}`, []string{"load-balancer-configuration:edge:lb", "secret:tls:cert"}},
		{`{"apiVersion":"gateway.networking.k8s.io/v1","kind":"HTTPRoute","metadata":{"namespace":"web"},"spec":{"rules":[{"filters":[{"type":"RequestMirror","requestMirror":{"backendRef":{"name":"mirror"}}}],"backendRefs":[{"namespace":"other","name":"api"},{"name":"canary","namespace":3}]}]}}`, []string{"service:other:api", "service:web:mirror"}},
		{`{"apiVersion":"karpenter.k8s.aws/v1","kind":"EC2NodeClass","spec":{"subnetSelectorTerms":[{"id":"subnet-01234567"},{"tags":{"secret":"canary"}}],"securityGroupSelectorTerms":[{"id":"sg-01234567"}],"amiSelectorTerms":[{"id":"ami-01234567"}],"userData":"canary"}}`, []string{"ami:ami-01234567", "security-group:sg-01234567", "subnet:subnet-01234567"}},
		{`{"apiVersion":"argoproj.io/v1alpha1","kind":"Application","metadata":{"namespace":"tenant"},"spec":{"project":"web","destination":{"server":"https://kubernetes.default.svc","namespace":"shop"},"source":{"repoURL":"canary","helm":{"values":"canary","releaseName":"shop-web"}}}}`, []string{"argo-project:web", "destination-namespace:shop", "helm-render:shop:shop-web"}},
		{`{"apiVersion":"networking.k8s.io/v1","kind":"Ingress","metadata":{"namespace":"shop","annotations":{"kubernetes.io/ingress.class":"alb"}}}`, []string{"legacy-ingress-class:alb"}},
		{`{"apiVersion":"networking.k8s.io/v1","kind":"IngressClass","spec":{"parameters":{"apiGroup":"elbv2.k8s.aws","kind":"IngressClassParams","scope":"Namespace","namespace":"team","name":"custom"}}}`, nil},
		{`{"apiVersion":"karpenter.k8s.aws/v1","kind":"EC2NodeClass","spec":{"role":"workers+blue@example.com"}}`, []string{"iam-role:workers+blue@example.com"}},
	} {
		e := inspectJSON(t, tc.object)
		if e.Blocked || len(e.Owners) > 0 || !slices.Equal(e.Relationships, tc.want) {
			t.Errorf("want %v; got %+v", tc.want, e)
		}
	}
}

func TestArgoHelmConflict(t *testing.T) {
	e := inspectJSON(t, `{"apiVersion":"v1","kind":"Service","metadata":{"namespace":"team","name":"app","labels":{"app.kubernetes.io/managed-by":"Helm"},"annotations":{"meta.helm.sh/release-name":"web","meta.helm.sh/release-namespace":"team","argocd.argoproj.io/tracking-id":"app:/Service:team/app"}}}`)
	if !e.Blocked || !slices.Equal(e.Owners, []string{"argocd:app", "helm:team/web"}) || !slices.Contains(e.Conflicts, "argocd+helm") {
		t.Fatalf("missed competing ownership: %+v", e)
	}
}
