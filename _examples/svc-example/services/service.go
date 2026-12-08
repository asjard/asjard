package services

import (
	"context"
	"protos-repo/example/api/v1/user"

	"svc-example/datas"

	"github.com/asjard/asjard/v2/core/bootstrap"
	"github.com/asjard/asjard/v2/core/config"
	"github.com/asjard/asjard/v2/pkg/stores/xgorm"
)

type Svcs struct {
	UserSvc           *UserSvc
	UserCreditCardSvc *datas.UserCreditCard

	UserMQ *user.UserAmqpClient
}
type ServiceContext struct {
	*Svcs
}

func NewServiceContext() *ServiceContext {
	s := &ServiceContext{}
	bootstrap.AddBootstrap(s)
	s.Svcs = &Svcs{
		UserSvc:           NewUserSvc(),
		UserCreditCardSvc: &datas.UserCreditCard{},
		UserMQ:            user.NewUserAmqpClient(),
	}
	return s
}

func (s *ServiceContext) Start() error {
	if config.GetBool("dbAutoMigrate", false) {
		db, err := xgorm.DB(context.Background())
		if err != nil {
			return err
		}
		if err := db.AutoMigrate(&datas.User{}, &datas.UserCreditCard{}); err != nil {
			return err
		}
	}
	return nil
}
func (s *ServiceContext) Stop() {}
