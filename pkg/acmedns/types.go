package acmedns

// SmBind config: the smbind DNS-administration endpoint used to verify that
// update credentials may modify a zone. Mandatory.
type smbindconfig struct {
	URL string `toml:"url"`
}

// AcmeDnsConfig holds the config structure
type AcmeDnsConfig struct {
	General   general
	Database  dbsettings
	API       httpapi
	Logconfig logconfig
	Smbind    smbindconfig
}

// Config file general section
type general struct {
	Listen        string
	Proto         string `toml:"protocol"`
	Domain        string
	Nsname        string
	Nsadmin       string
	Debug         bool
	StaticRecords []string `toml:"records"`
}

type dbsettings struct {
	Engine     string
	Connection string
}

// API config
type httpapi struct {
	Domain            string `toml:"api_domain"`
	IP                string
	AutocertPort      string `toml:"autocert_port"`
	Port              string `toml:"port"`
	TLS               string
	TLSCertPrivkey    string `toml:"tls_cert_privkey"`
	TLSCertFullchain  string `toml:"tls_cert_fullchain"`
	ACMECacheDir      string `toml:"acme_cache_dir"`
	NotificationEmail string `toml:"notification_email"`
	CorsOrigins       []string
	HSTSEnabled       bool `toml:"hsts_enabled"`
	HSTSMaxAge        int  `toml:"hsts_max_age"`
	HSTSIncludeSubDom bool `toml:"hsts_include_subdomains"`
	HSTSPreload       bool `toml:"hsts_preload"`
}

// Logging config
type logconfig struct {
	Level   string `toml:"loglevel"`
	Logtype string `toml:"logtype"`
	File    string `toml:"logfile"`
	Format  string `toml:"logformat"`
}

// ACMETxtPost holds the DNS part of an update request
type ACMETxtPost struct {
	Subdomain string `json:"subdomain"`
	Value     string `json:"txt"`
}
