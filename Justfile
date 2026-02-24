cluster_name := "catflap"
gateway_api_version := "v1.4.1"

setup-cluster: build-proxy-image
    kind create cluster --name {{ cluster_name }}
    kubectl apply --server-side -f https://github.com/kubernetes-sigs/gateway-api/releases/download/{{ gateway_api_version }}/standard-install.yaml
    kind load docker-image {{ proxy_image }} --name {{ cluster_name }}
    kubectl apply -f dev/
    cloud-provider-kind > /dev/null 2>&1 &

cleanup-cluster:
    -pkill -f cloud-provider-kind
    kind delete cluster --name {{ cluster_name }}

proxy_image := "catflap-proxy:latest"

build-proxy-image:
    docker build -t {{ proxy_image }} -f Dockerfile.proxy .

load-proxy-image: build-proxy-image
    kind load docker-image {{ proxy_image }} --name {{ cluster_name }}

run:
    go run cmd/manager/main.go

demo-port-forward:
    kubectl port-forward service/catflap-proxy-test-gateway 8080:80

demo-logs:
    kubectl logs -f deployment/catflap-proxy-test-gateway

demo-curl:
    curl -s -H "Host: app.example.com" http://localhost:8080

demo-curl-unknown:
    curl -s -o /dev/null -w "%{http_code}" -H "Host: unknown.example.com" http://localhost:8080
