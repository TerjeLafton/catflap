---
title: Learning Kubernetes Gateway API by building one
---

Learning through implementing
---

- Understand how it works under the hood
- Easier to get a good grasp of concepts
- Motivation through understanding

<!-- end_slide -->

What is Gateway API?
---

- Successor to Ingress
- Supported by Envoy, Istio, Nginx, Cilium, and more
- Three key resources: **GatewayClass**, **Gateway**, **HTTPRoute**

<!-- end_slide -->

Kubernetes Operators
---

- One or more controllers that watch for changes to resources
- Reconciles desired state with actual state
- Our operator watches GatewayClass, Gateway, and HTTPRoute

<!-- end_slide -->

<!-- jump_to_middle -->

**Catflap** — a barebones Gateway API implementation
---

<!-- end_slide -->

GatewayClass
---

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: GatewayClass
metadata:
  name: catflap
spec:
  controllerName: catflap.io/gateway-controller
```

<!-- end_slide -->

GatewayClass Reconciler — Setup
---

```go {all|1,8}
const controllerName = "catflap.io/gateway-controller"

func (r *GatewayClassReconciler) SetupWithManager(mgr ctrl.Manager) error {
    return ctrl.NewControllerManagedBy(mgr).
        For(&gatewayv1.GatewayClass{}, builder.WithPredicates(
            predicate.NewPredicateFuncs(func(object client.Object) bool {
                gwc, ok := object.(*gatewayv1.GatewayClass)
                return ok && gwc.Spec.ControllerName == controllerName
            }),
        )).
        Complete(r)
}
```

<!-- end_slide -->

GatewayClass Reconciler — Reconcile
---

```go {all|1|2-5|7-13}
func (r *GatewayClassReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
    var gatewayClass gatewayv1.GatewayClass
    if err := r.Get(ctx, req.NamespacedName, &gatewayClass); err != nil {
        return ctrl.Result{}, client.IgnoreNotFound(err)
    }

    meta.SetStatusCondition(&gatewayClass.Status.Conditions, metav1.Condition{
        Type:    string(gatewayv1.GatewayClassConditionStatusAccepted),
        Status:  metav1.ConditionTrue,
        Reason:  string(gatewayv1.GatewayClassReasonAccepted),
        Message: "GatewayClass is accepted",
    })
    r.Status().Update(ctx, &gatewayClass)

    return ctrl.Result{}, nil
}
```

<!-- end_slide -->

GatewayClass — Result
---

```yaml
# kubectl get gatewayclass catflap -o yaml
apiVersion: gateway.networking.k8s.io/v1
kind: GatewayClass
metadata:
  name: catflap
spec:
  controllerName: catflap.io/gateway-controller
status:
  conditions:
  - message: GatewayClass is accepted
    reason: Accepted
    status: "True"
    type: Accepted
```

<!-- end_slide -->

Gateway
---

```yaml {all|7|8-11}
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: test-gateway
  namespace: default
spec:
  gatewayClassName: catflap
  listeners:
  - name: http
    protocol: HTTP
    port: 80
```

<!-- end_slide -->

Gateway — the aha moment (at least for me)
---

We have been told:
- Set up a gateway
- Make it listen on port 80 for HTTP traffic

<!-- pause -->

But what do we do with this information?

<!-- pause -->

**This is just a request to provision infrastructure.**

<!-- pause -->

Our job: create a proxy that can serve traffic.

<!-- end_slide -->

Gateway Reconciler — Setup
---

```go
func (r *GatewayReconciler) SetupWithManager(mgr ctrl.Manager) error {
    return ctrl.NewControllerManagedBy(mgr).
        For(&gatewayv1.Gateway{}).
        Complete(r)
}
```

<!-- end_slide -->

Gateway Reconciler — Is this ours?
---

```go {all|4-7|9-15|1,17-19}
const controllerName = "catflap.io/gateway-controller"

func (r *GatewayReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
    var gateway gatewayv1.Gateway
    if err := r.Get(ctx, req.NamespacedName, &gateway); err != nil {
        return ctrl.Result{}, client.IgnoreNotFound(err)
    }

    var gatewayClass gatewayv1.GatewayClass
    gatewayClassKey := client.ObjectKey{
        Name: string(gateway.Spec.GatewayClassName),
    }
    if err := r.Get(ctx, gatewayClassKey, &gatewayClass); err != nil {
        return ctrl.Result{}, client.IgnoreNotFound(err)
    }

    if gatewayClass.Spec.ControllerName != controllerName {
        return ctrl.Result{}, nil
    }
    // ...
}
```

<!-- end_slide -->

Gateway Reconciler — Create Deployment
---

```go {all|3|7-24|13-20}
deployment := &appsv1.Deployment{
    ObjectMeta: metav1.ObjectMeta{
        Name:      fmt.Sprintf("catflap-proxy-%s", gateway.Name),
        Namespace: gateway.Namespace,
    },
}
controllerutil.CreateOrUpdate(ctx, r.Client, deployment, func() error {
    deployment.Spec.Replicas = ptr.To(int32(1))
    deployment.Spec.Selector = &metav1.LabelSelector{MatchLabels: labels}
    deployment.Spec.Template = corev1.PodTemplateSpec{
        ObjectMeta: metav1.ObjectMeta{Labels: labels},
        Spec: corev1.PodSpec{
            Containers: []corev1.Container{{
                Name:            "proxy",
                Image:           "catflap-proxy:latest",
                ImagePullPolicy: corev1.PullNever,
                Ports: []corev1.ContainerPort{{
                    ContainerPort: 8080,
                }},
            }},
        },
    }
    return ctrl.SetControllerReference(&gateway, deployment, r.Scheme)
})
```

<!-- end_slide -->

Gateway Reconciler — Create Service
---

```go {all|3|7-18|10-16}
service := &corev1.Service{
    ObjectMeta: metav1.ObjectMeta{
        Name:      fmt.Sprintf("catflap-proxy-%s", gateway.Name),
        Namespace: gateway.Namespace,
    },
}
controllerutil.CreateOrUpdate(ctx, r.Client, service, func() error {
    service.Spec.Type = corev1.ServiceTypeLoadBalancer
    service.Spec.Selector = labels
    for _, l := range gateway.Spec.Listeners {
        service.Spec.Ports = append(service.Spec.Ports, corev1.ServicePort{
            Name:       string(l.Name),
            Port:       int32(l.Port),
            TargetPort: intstr.FromInt(8080),
        })
    }
    return ctrl.SetControllerReference(&gateway, service, r.Scheme)
})
```

<!-- end_slide -->

Gateway — Result
---

```yaml
# kubectl get gateway test-gateway -o yaml
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: test-gateway
  namespace: default
spec:
  gatewayClassName: catflap
  listeners:
  - name: http
    port: 80
    protocol: HTTP
status:
  conditions:
  - message: Waiting for controller
    reason: Pending
    status: Unknown
    type: Accepted
  - message: Waiting for controller
    reason: Pending
    status: Unknown
    type: Programmed
```

<!-- end_slide -->

Gateway — Deployment
---

```yaml {all|5|7-9|17-21}
# kubectl get deployment catflap-proxy-test-gateway -o yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: catflap-proxy-test-gateway
  namespace: default
  ownerReferences:
  - kind: Gateway
    name: test-gateway
spec:
  replicas: 1
  selector:
    matchLabels:
      catflap.io/gateway: test-gateway
  template:
    spec:
      containers:
      - image: catflap-proxy:latest
        name: proxy
        ports:
        - containerPort: 8080
```

<!-- end_slide -->

Gateway — Service
---

```yaml {all|5|7-9|11|14-17}
# kubectl get service catflap-proxy-test-gateway -o yaml
apiVersion: v1
kind: Service
metadata:
  name: catflap-proxy-test-gateway
  namespace: default
  ownerReferences:
  - kind: Gateway
    name: test-gateway
spec:
  type: LoadBalancer
  selector:
    catflap.io/gateway: test-gateway
  ports:
  - name: http
    port: 80
    targetPort: 8080
```

<!-- end_slide -->

Test Backend
---

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: test-backend
spec:
  replicas: 1
  template:
    spec:
      containers:
      - name: nginx
        image: nginx:alpine
        ports:
        - containerPort: 80
---
apiVersion: v1
kind: Service
metadata:
  name: test-backend
spec:
  selector:
    app: test-backend
  ports:
  - port: 80
    targetPort: 80
```

<!-- end_slide -->

HTTPRoute
---

```yaml {all|7-8|9-10|12-14}
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: test-route
  namespace: default
spec:
  parentRefs:
  - name: test-gateway
  hostnames:
  - "app.example.com"
  rules:
  - backendRefs:
    - name: test-backend
      port: 80
```

<!-- end_slide -->

HTTPRoute — another aha moment
---

We have been told:
- Route traffic for `app.example.com` to `test-backend:80`
- Configure this on our gateway `test-gateway`

<!-- pause -->

**This is just a request to configure our proxy.**

<!-- pause -->

Our job: update the proxy's configuration.

<!-- end_slide -->

HTTPRoute — ConfigMap
---

- We can use a ConfigMap to store the proxy configuration
- The proxy reads its config from a mounted file
- The Gateway reconciler creates the ConfigMap and mounts it

<!-- end_slide -->

HTTPRoute — Extending the Gateway Reconciler
---

```go {all|1-6|17-20}
configMap := &corev1.ConfigMap{
    ObjectMeta: metav1.ObjectMeta{
        Name:      fmt.Sprintf("catflap-proxy-%s", gateway.Name),
        Namespace: gateway.Namespace,
    },
}
controllerutil.CreateOrUpdate(ctx, r.Client, configMap, func() error {
    if configMap.Data == nil {
        configMap.Data = map[string]string{"config.json": "{}"}
    }
    return ctrl.SetControllerReference(&gateway, configMap, r.Scheme)
})

// In the Deployment spec:
Containers: []corev1.Container{{
    // ...
    VolumeMounts: []corev1.VolumeMount{{
        Name:      "config",
        MountPath: "/etc/catflap",
        ReadOnly:  true,
    }},
}}
```

<!-- end_slide -->

HTTPRoute — Config struct
---

```go
type Config struct {
    Routes []Route `json:"routes"`
}

type Route struct {
    Hostnames  []string   `json:"hostnames,omitempty"`
    BackendRef BackendRef `json:"backendRef"`
}

type BackendRef struct {
    Name      string `json:"name"`
    Namespace string `json:"namespace"`
    Port      int    `json:"port"`
}
```

<!-- end_slide -->

HTTPRoute Reconciler — Setup
---

```go
func (r *HTTPRouteReconciler) SetupWithManager(mgr ctrl.Manager) error {
    return ctrl.NewControllerManagedBy(mgr).
        For(&gatewayv1.HTTPRoute{}).
        Complete(r)
}
```

<!-- end_slide -->

HTTPRoute Reconciler — Is this for our gateway?
---

```go {all|2-5|7|8-18|9-10|12-13|15-17}
func (r *HTTPRouteReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
    var route gatewayv1.HTTPRoute
    if err := r.Get(ctx, req.NamespacedName, &route); err != nil {
        return ctrl.Result{}, client.IgnoreNotFound(err)
    }

    var myGateways []gatewayv1.Gateway
    for _, parentRef := range route.Spec.ParentRefs {
        var gateway gatewayv1.Gateway
        r.Get(ctx, client.ObjectKey{Name: string(parentRef.Name)}, &gateway)

        var gatewayClass gatewayv1.GatewayClass
        r.Get(ctx, client.ObjectKey{Name: string(gateway.Spec.GatewayClassName)}, &gatewayClass)

        if gatewayClass.Spec.ControllerName == controllerName {
            myGateways = append(myGateways, gateway)
        }
    }
    // ...
}
```

<!-- end_slide -->

HTTPRoute Reconciler — Update ConfigMap
---

```go {all|1-2|4-5|7-10|12-13}
var routes gatewayv1.HTTPRouteList
r.List(ctx, &routes)

for _, gateway := range myGateways {
    cfg := buildConfig(gateway.GetName(), routes)

    data, _ := json.Marshal(cfg)

    var configMap corev1.ConfigMap
    r.Get(ctx, configMapKey, &configMap)

    configMap.Data = map[string]string{"config.json": string(data)}
    r.Update(ctx, &configMap)
}
```

<!-- end_slide -->

HTTPRoute Reconciler — Build Config
---

```go {all|3-5|7-10|12}
func buildConfig(gatewayName string, routes gatewayv1.HTTPRouteList) *config.Config {
    var cfg config.Config
    for _, httpRoute := range routes.Items {
        if !routeTargetsGateway(httpRoute, gatewayName) {
            continue
        }

        route := config.Route{
            Hostnames:  httpRoute.Spec.Hostnames,
            BackendRef: httpRoute.Spec.Rules[0].BackendRefs[0],
        }
        cfg.Routes = append(cfg.Routes, route)
    }
    return &cfg
}
```

<!-- end_slide -->

HTTPRoute — Result
---

```yaml
# kubectl get httproute test-route -o yaml
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: test-route
  namespace: default
spec:
  hostnames:
  - app.example.com
  parentRefs:
  - kind: Gateway
    name: test-gateway
  rules:
  - backendRefs:
    - kind: Service
      name: test-backend
      port: 80
```

<!-- end_slide -->

HTTPRoute — ConfigMap Result
---

```yaml
# kubectl get configmap catflap-proxy-test-gateway -o yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: catflap-proxy-test-gateway
  namespace: default
  ownerReferences:
  - kind: Gateway
    name: test-gateway
data:
  config.json: |
    {
      "routes": [{
        "hostnames": ["app.example.com"],
        "backendRef": {
          "name": "test-backend",
          "namespace": "default",
          "port": 80
        }
      }]
    }
```

<!-- end_slide -->

The Proxy — Config Reloading
---

```go {all|1-9|11-23}
// Watch for config changes
go func() {
    for event := range watcher.Events {
        if event.Has(fsnotify.Create) || event.Has(fsnotify.Write) {
            updated, _ := loadConfig()
            cfg.Store(updated)
        }
    }
}()

func loadConfig() (*config.Config, error) {
    data, err := os.ReadFile("/etc/catflap/config.json")
    if err != nil {
        return nil, err
    }

    var cfg config.Config
    json.Unmarshal(data, &cfg)

    return &cfg, nil
}
```

<!-- end_slide -->

The Proxy — Routing
---

```go {all|2-3|5-16|6|7-12}
http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
    currentCfg := cfg.Load()
    host := strings.Split(r.Host, ":")[0]

    for _, route := range currentCfg.Routes {
        if slices.Contains(route.Hostnames, host) {
            target, _ := url.Parse(fmt.Sprintf(
                "http://%s.%s.svc:%d",
                route.BackendRef.Name,
                route.BackendRef.Namespace,
                route.BackendRef.Port,
            ))
            httputil.NewSingleHostReverseProxy(target).ServeHTTP(w, r)
            return
        }
    }
    http.NotFound(w, r)
})
```

<!-- end_slide -->

Real world — Gateway
---

- **Traefik** — The controller *is* the proxy, no separate provisioning
- **NGINX Gateway Fabric** — NGINX runs alongside the controller in the same pod
- **Envoy Gateway** — Provisions an Envoy proxy Deployment + Service per Gateway

<!-- end_slide -->

Real world — HTTPRoute
---

- **Traefik** — Updates in-memory routing rules directly
- **NGINX Gateway Fabric** — Generates `nginx.conf` and reloads NGINX
- **Envoy Gateway** — Translates routes and pushes config via gRPC

<!-- end_slide -->

<!-- jump_to_middle -->

Demo time!
---
