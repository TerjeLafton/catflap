package config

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
