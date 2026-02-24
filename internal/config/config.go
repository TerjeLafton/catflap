package config

type Config struct {
	Routes []Route `json:"routes"`
}

type Route struct {
	Hostnames []string `json:"hostnames,omitempty"`
	Rules     []Rule   `json:"rules"`
}

type Rule struct {
	Matches     []Match      `json:"matches"`
	BackendRefs []BackendRef `json:"backendRefs"`
}

type Match struct {
	Path   *PathMatch `json:"path,omitempty"`
	Method string     `json:"method,omitempty"`
}

type PathMatch struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type BackendRef struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	Port      int    `json:"port"`
	Weight    int    `json:"weight"`
}
