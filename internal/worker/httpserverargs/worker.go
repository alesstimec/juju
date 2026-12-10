// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package httpserverargs

import (
	"context"

	"github.com/juju/clock"
	"github.com/juju/errors"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/catacomb"
	"gopkg.in/tomb.v2"

	"github.com/juju/juju/apiserver/apiserverhttp"
	"github.com/juju/juju/apiserver/authentication"
	"github.com/juju/juju/apiserver/stateauthenticator"
	"github.com/juju/juju/controller"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/permission"
	coreuser "github.com/juju/juju/core/user"
	"github.com/juju/juju/internal/auth"
	"github.com/juju/juju/internal/services"
)

type workerConfig struct {
	domainServicesGetter    DomainServicesGetter
	controllerConfigService ControllerConfigService
	accessService           AccessService
	modelService            ModelService
	mux                     *apiserverhttp.Mux
	clock                   clock.Clock
	newStateAuthenticatorFn NewStateAuthenticatorFunc
}

func (w workerConfig) Validate() error {
	if w.domainServicesGetter == nil {
		return errors.NotValidf("empty domainServicesGetter")
	}
	if w.controllerConfigService == nil {
		return errors.NotValidf("empty controllerConfigService")
	}
	if w.accessService == nil {
		return errors.NotValidf("empty accessService")
	}
	if w.mux == nil {
		return errors.NotValidf("empty mux")
	}
	if w.clock == nil {
		return errors.NotValidf("empty clock")
	}
	if w.newStateAuthenticatorFn == nil {
		return errors.NotValidf("empty newStateAuthenticatorFn")
	}
	return nil
}

type argsWorker struct {
	catacomb        catacomb.Catacomb
	cfg             workerConfig
	authenticator   *stateauthenticator.Authenticator
	managedServices *managedServices
}

func newWorker(cfg workerConfig) (worker.Worker, error) {
	if err := cfg.Validate(); err != nil {
		return nil, errors.Trace(err)
	}
	w := argsWorker{
		cfg: cfg,
		managedServices: newManagedServices(
			cfg.domainServicesGetter,
			cfg.controllerConfigService,
			cfg.accessService,
			cfg.modelService,
		),
	}

	if err := catacomb.Invoke(catacomb.Plan{
		Name: "http-server-args",
		Site: &w.catacomb,
		Work: w.loop,
		Init: []worker.Worker{
			w.managedServices,
		},
	}); err != nil {
		return nil, errors.Trace(err)
	}

	authenticator, err := w.cfg.newStateAuthenticatorFn(
		w.catacomb.Context(context.Background()),
		w.managedServices,
		w.managedServices,
		cfg.modelService,
		w.cfg.clock,
	)
	if err != nil {
		return nil, errors.Trace(err)
	}
	w.authenticator = authenticator

	return &w, nil
}

// Kill is part of the worker.Worker interface.
func (w *argsWorker) Kill() {
	w.catacomb.Kill(nil)
}

// Wait is part of the worker.Worker interface.
func (w *argsWorker) Wait() error {
	return w.catacomb.Wait()
}

func (w *argsWorker) loop() error {
	<-w.catacomb.Dying()
	return w.catacomb.ErrDying()
}

// managedServices is a ControllerConfigService and a AccessService that wraps
// the underlying services and cancels the context when the tomb is dying.
// This is because the location of the request is not cancellable, so we need
// the ability to cancel the request when the tomb is dying. This should
// prevent any lockup when the controller is shutting down.
type managedServices struct {
	tomb                    tomb.Tomb
	domainServicesGetter    DomainServicesGetter
	controllerConfigService ControllerConfigService
	accessService           AccessService
	modelService            ModelService
}

func newManagedServices(
	domainServicesGetter DomainServicesGetter,
	controllerConfigService ControllerConfigService,
	accessService AccessService,
	modelService ModelService,
) *managedServices {
	w := &managedServices{
		domainServicesGetter:    domainServicesGetter,
		controllerConfigService: controllerConfigService,
		accessService:           accessService,
		modelService:            modelService,
	}
	w.tomb.Go(func() error {
		<-w.tomb.Dying()
		return tomb.ErrDying
	})
	return w
}

// ControllerConfig is part of the ControllerConfigService interface.
func (b *managedServices) ControllerConfig(ctx context.Context) (controller.Config, error) {
	return b.controllerConfigService.ControllerConfig(b.tomb.Context(ctx))
}

// GetUserByAuth is part of the AccessService interface.
func (b *managedServices) GetUserByAuth(ctx context.Context, name coreuser.Name, password auth.Password) (coreuser.User, error) {
	return b.accessService.GetUserByAuth(b.tomb.Context(ctx), name, password)
}

// GetUserByName is part of the AccessService interface.
func (b *managedServices) GetUserByName(ctx context.Context, name coreuser.Name) (coreuser.User, error) {
	return b.accessService.GetUserByName(b.tomb.Context(ctx), name)
}

// ReadUserAccessLevelForTarget returns the user access level for the given
// user on the given target. A NotValid error is returned if the subject
// (user) string is empty, or the target is not valid. Any errors from the
// state layer are passed through. If the access level of a user cannot be
// found then [accesserrors.AccessNotFound] is returned.
func (b *managedServices) ReadUserAccessLevelForTarget(
	ctx context.Context, subject coreuser.Name, target permission.ID,
) (permission.Access, error) {
	return b.accessService.ReadUserAccessLevelForTarget(b.tomb.Context(ctx), subject, target)
}

// UpdateLastModelLogin updates the last login time for the user with the
// given name.
func (b *managedServices) UpdateLastModelLogin(ctx context.Context, name coreuser.Name, modelUUID coremodel.UUID) error {
	return b.accessService.UpdateLastModelLogin(b.tomb.Context(ctx), name, modelUUID)
}

// GetAgentPasswordServiceForModel returns a AgentPasswordService for the given
// model.
func (b *managedServices) GetAgentPasswordServiceForModel(ctx context.Context, modelUUID coremodel.UUID) (authentication.AgentPasswordService, error) {
	services, err := b.ServicesForModel(b.tomb.Context(ctx), modelUUID)
	if err != nil {
		return nil, errors.Trace(err)
	}
	return services.AgentPassword(), nil
}

// ServicesForModel returns a DomainServices for the given model.
func (b *managedServices) ServicesForModel(ctx context.Context, modelID coremodel.UUID) (services.DomainServices, error) {
	return b.domainServicesGetter.ServicesForModel(b.tomb.Context(ctx), modelID)
}

// Kill is part of the worker.Worker interface.
func (b *managedServices) Kill() {
	b.tomb.Kill(nil)
}

// Wait is part of the worker.Worker interface.
func (b *managedServices) Wait() error {
	return b.tomb.Wait()
}
