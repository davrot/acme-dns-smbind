package acmedns

import (
	"database/sql"
)

type AcmednsDB interface {
	GetTXTForDomain(string) ([]string, error)
	Update(ACMETxtPost) error
	GetBackend() *sql.DB
	SetBackend(*sql.DB)
	Close()
}

type AcmednsNS interface {
	Start(errorChannel chan error)
	SetOwnAuthKey(key string)
	SetNotifyStartedFunc(func())
	ParseRecords()
}
