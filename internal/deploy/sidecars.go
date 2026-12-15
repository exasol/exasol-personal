// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/exasol/exasol-personal/assets/resourcedata"
	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/localinstall"
	"github.com/exasol/exasol-personal/internal/localruntime"
	"github.com/exasol/exasol-personal/internal/sidecar"
)

type SidecarEndpoint struct {
	IP   string `json:"ip"`
	Port int    `json:"port"`
	// Empty unless the port declares an application protocol.
	URL string `json:"url,omitempty"`
}

const (
	sidecarReconciliationComplete = "complete"
	sidecarReconciliationPending  = "pending"
	sidecarReconciliationUnknown  = "unknown"
)

type SidecarResult struct {
	Name               string            `json:"name"`
	Enabled            bool              `json:"enabled"`
	NothingToRemove    bool              `json:"nothingToRemove,omitempty"`
	Running            bool              `json:"running"`
	RestartRequired    bool              `json:"restartRequired"`
	State              string            `json:"state"`
	Reconciliation     string            `json:"reconciliation"`
	ExitCode           int               `json:"exitCode"`
	Health             string            `json:"health"`
	HealthError        string            `json:"healthError,omitempty"`
	Error              string            `json:"error,omitempty"`
	LastOperationError string            `json:"lastOperationError,omitempty"`
	Endpoints          []SidecarEndpoint `json:"endpoints"`
	// Invalid marks a saved file that failed validation; Error says why.
	Invalid bool `json:"invalid,omitempty"`
}

type SidecarAvailability struct {
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	Architectures []string `json:"architectures"`
	Supported     bool     `json:"supported"`
	Enabled       bool     `json:"enabled"`
	// The saved host ports, or the catalog's for a sidecar without a saved
	// definition, so a user can name them in --ports before enabling.
	Ports string `json:"ports,omitempty"`
	// Unsupported says why, so a listing explains itself.
	Unsupported string `json:"unsupported,omitempty"`
	// Error carries the saved file's error when that file is invalid.
	Error string `json:"error,omitempty"`
}

type deploymentSidecars struct {
	deployment    config.DeploymentDir
	templates     sidecar.Resolver
	runtime       sidecarRuntime
	ports         localPortAllocator
	databasePorts string
}

type SidecarNetworkUnsupportedError = localinstall.ServiceNetworkUnsupportedError

var ErrSidecarRestartRequired = errors.New(
	"enabled sidecars require a deployment restart",
)

func ListSidecars(deployment config.DeploymentDir) ([]SidecarAvailability, error) {
	// The catalog stays browsable before a deployment exists.
	manifest, err := config.ReadInfrastructureManifest(deployment)
	if errors.Is(err, config.ErrMissingInfrastructureManifest) {
		return catalogAvailability(sidecar.Document{}, runtime.GOARCH)
	}
	if err != nil {
		return nil, err
	}
	kind, err := resolveBackendKind(manifest)
	if err != nil {
		return nil, err
	}
	if kind != backendTypeLocal {
		return unsupportedAvailability(kind, nil)
	}
	document, err := config.ReadSidecars(deployment)
	if err != nil {
		return nil, err
	}

	return catalogAvailability(document, runtime.GOARCH)
}

// unsupportedAvailability reports the catalog against a deployment that
// cannot run sidecars at all.
func unsupportedAvailability(
	kind string, templates sidecar.Resolver,
) ([]SidecarAvailability, error) {
	catalog, err := sidecarCatalog(templates)
	if err != nil {
		return nil, err
	}
	entries := catalog.Entries()
	result := make([]SidecarAvailability, 0, len(entries))
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		result = append(result, SidecarAvailability{
			Name:          name,
			Description:   entries[name].Description,
			Architectures: slices.Clone(entries[name].Architectures),
			Ports:         hostPortEntries(entries[name].Container.Ports),
			Unsupported:   "not supported for " + kind + " deployments",
		})
	}

	return result, nil
}

func catalogAvailability(
	document sidecar.Document,
	architecture string,
) ([]SidecarAvailability, error) {
	catalog, err := sidecarCatalog(nil)
	if err != nil {
		return nil, err
	}
	entries := catalog.Entries()
	result := make([]SidecarAvailability, 0, len(entries))
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		entry := entries[name]
		ports := entry.Container.Ports
		if saved, ok := document.Sidecars[name]; ok {
			ports = saved.Container.Ports
		} else if document.Invalid[name] != nil {
			ports = nil
		}
		result = append(result, SidecarAvailability{
			Name:          name,
			Description:   entry.Description,
			Architectures: slices.Clone(entry.Architectures),
			Supported:     slices.Contains(entry.Architectures, architecture),
			Enabled:       enabledSidecar(document, name),
			Ports:         hostPortEntries(ports),
			Error:         errorText(document.Invalid[name]),
		})
	}

	return result, nil
}

// EnableSidecar with wait reports the sidecar once it is no longer starting,
// or once its probes' window has passed.
func EnableSidecar(
	ctx context.Context, deployment config.DeploymentDir, name, ports string, wait bool,
) (SidecarResult, error) {
	return enableSidecarTemplate(ctx, deployment, nil, name, ports, wait)
}

func enableSidecarTemplate(
	ctx context.Context, deployment config.DeploymentDir, templates sidecar.Resolver,
	name, ports string, wait bool,
) (SidecarResult, error) {
	// Templates first, so a command can enable what the catalog does not carry.
	return withSidecar(
		ctx,
		deployment,
		templates,
		func(sidecars *deploymentSidecars) (SidecarResult, error) {
			result, err := sidecars.enable(ctx, name, ports)
			if err != nil || !wait {
				return result, err
			}

			return sidecars.awaitHealth(ctx, name, result)
		},
	)
}

func DisableSidecar(
	ctx context.Context, deployment config.DeploymentDir, name string,
) (SidecarResult, error) {
	return withSidecar(
		ctx,
		deployment,
		nil,
		func(sidecars *deploymentSidecars) (SidecarResult, error) {
			return sidecars.disable(ctx, name, false)
		},
	)
}

// RemoveSidecar disables a sidecar and deletes its saved entry, so a later
// enable starts again from the catalog template.
func RemoveSidecar(
	ctx context.Context, deployment config.DeploymentDir, name string,
) (SidecarResult, error) {
	return withSidecar(
		ctx,
		deployment,
		nil,
		func(sidecars *deploymentSidecars) (SidecarResult, error) {
			return sidecars.disable(ctx, name, true)
		},
	)
}

func GetSidecarStatus(
	ctx context.Context, deployment config.DeploymentDir, name string,
) (SidecarResult, error) {
	return withSidecar(
		ctx,
		deployment,
		nil,
		func(sidecars *deploymentSidecars) (SidecarResult, error) {
			// Only a caller-supplied name can be a typo.
			if err := sidecars.knownName(name); err != nil {
				return SidecarResult{}, err
			}

			return sidecars.status(ctx, name)
		},
	)
}

// GetAllSidecarStatus reports the saved sidecars in name order.
func GetAllSidecarStatus(
	ctx context.Context, deployment config.DeploymentDir,
) ([]SidecarResult, error) {
	operations, err := newDeploymentSidecars(ctx, deployment, nil)
	if err != nil {
		return nil, err
	}
	document, err := config.ReadSidecars(deployment)
	if err != nil {
		return nil, err
	}
	names := document.AllNames()
	results := make([]SidecarResult, 0, len(names))
	for _, name := range names {
		if invalid := document.Invalid[name]; invalid != nil {
			results = append(results, SidecarResult{
				Name: name, Invalid: true, Error: invalid.Error(),
			})

			continue
		}
		result, err := operations.status(ctx, name)
		if err != nil {
			return nil, err
		}
		results = append(results, result)
	}

	return results, nil
}

func withSidecar[T any](
	ctx context.Context, deployment config.DeploymentDir, templates sidecar.Resolver,
	action func(*deploymentSidecars) (T, error),
) (T, error) {
	operations, err := newDeploymentSidecars(ctx, deployment, templates)
	if err != nil {
		var zero T

		return zero, err
	}

	return action(operations)
}

func newDeploymentSidecars(
	ctx context.Context,
	deployment config.DeploymentDir,
	templates sidecar.Resolver,
) (*deploymentSidecars, error) {
	manifest, err := config.ReadInfrastructureManifest(deployment)
	if err != nil {
		return nil, err
	}
	kind, err := resolveBackendKind(manifest)
	if err != nil {
		return nil, err
	}
	if kind != backendTypeLocal {
		return nil, ErrSidecarsUnsupported
	}
	selected, err := newLocalRuntime(ctx, deployment)
	if err != nil {
		return nil, err
	}

	operations := &deploymentSidecars{
		deployment: deployment,
		templates:  templates,
		runtime:    selected,
		ports:      newLocalPortAllocator(),
	}
	if manifest.Local != nil {
		operations.databasePorts = manifest.Local.Ports
	}

	return operations, nil
}

// MCPSidecarName is the catalog entry of the official Exasol MCP server.
const MCPSidecarName = "mcp"

// CatalogSupports reports whether the embedded catalog offers name on the
// architecture the launcher runs on.
func CatalogSupports(name string) bool {
	return catalogSupportsArchitecture(name, runtime.GOARCH)
}

func catalogSupportsArchitecture(name, architecture string) bool {
	catalog, err := sidecar.LoadCatalog(resourcedata.SidecarCatalogYAML)
	if err != nil {
		return false
	}
	entry, found := catalog.Sidecars[name]

	return found && slices.Contains(entry.Architectures, architecture)
}

func sidecarCatalog(templates sidecar.Resolver) (sidecar.Resolver, error) {
	embedded, err := sidecar.LoadCatalog(resourcedata.SidecarCatalogYAML)
	if err != nil {
		return nil, err
	}
	if templates == nil {
		return sidecar.Catalogs{embedded}, nil
	}

	return sidecar.Catalogs{templates, embedded}, nil
}

func (sidecars *deploymentSidecars) template(name string) (sidecar.Definition, error) {
	catalog, err := sidecarCatalog(sidecars.templates)
	if err != nil {
		return sidecar.Definition{}, err
	}
	entry, err := catalog.Resolve(name, runtime.GOARCH)

	return entry.Definition, err
}

func (sidecars *deploymentSidecars) enable(
	ctx context.Context,
	name, ports string,
) (SidecarResult, error) {
	deferred, err := sidecars.mutationDeferred()
	if err != nil {
		return SidecarResult{}, err
	}
	if !deferred {
		if err := sidecars.serviceNetworkSupported(ctx); err != nil {
			return SidecarResult{}, fmt.Errorf("cannot enable sidecar %q: %w", name, err)
		}
	}
	document, err := sidecars.read(name)
	if err != nil {
		return SidecarResult{}, err
	}
	definition, saved := document.Sidecars[name]
	if !saved {
		definition, err = sidecars.template(name)
		if err == nil && ports == "" {
			err = sidecars.selectHostPorts(ctx, document, name, &definition.Container, nil)
		}
		if err != nil {
			return SidecarResult{}, err
		}
	}
	if ports != "" {
		err = sidecars.setHostPorts(document, name, &definition.Container, ports)
		if err != nil {
			return SidecarResult{}, err
		}
	}
	if definition.Enabled == nil || !*definition.Enabled || ports != "" {
		definition.Enabled = new(true)
		if err := sidecars.save(ctx, name, &definition); err != nil {
			return SidecarResult{}, err
		}
	}

	return sidecars.applyAndReport(ctx, name)
}

func (sidecars *deploymentSidecars) serviceNetworkSupported(ctx context.Context) error {
	running, err := sidecars.runtime.SidecarHostRunning(ctx)
	if err != nil || !running {
		return err
	}
	manager, err := sidecars.runtime.Sidecars(ctx)
	if err != nil {
		return err
	}

	return manager.ServiceNetworkSupported(ctx)
}

func (sidecars *deploymentSidecars) disable(
	ctx context.Context, name string, remove bool,
) (SidecarResult, error) {
	deferred, err := sidecars.mutationDeferred()
	if err != nil {
		return SidecarResult{}, err
	}
	document, err := config.ReadSidecars(sidecars.deployment)
	if err != nil {
		return SidecarResult{}, err
	}
	// Removing deletes an invalid file, so the user need not fix it first.
	invalid := document.Invalid[name]
	if invalid != nil && !remove {
		return SidecarResult{}, invalid
	}
	definition, saved := document.Sidecars[name]
	if (!saved && invalid == nil) || (!remove && !definition.IsEnabled()) {
		failures, err := config.ReadSidecarState(sidecars.deployment)
		if err != nil {
			return SidecarResult{}, err
		}
		if _, pending := failures[name]; !pending {
			return SidecarResult{
				Name: name, State: "stopped", Reconciliation: sidecarReconciliationComplete,
				Endpoints: []SidecarEndpoint{}, NothingToRemove: true,
			}, nil
		}
	}
	if remove {
		err = sidecars.save(ctx, name, nil)
	} else if saved {
		definition.Enabled = new(false)
		err = sidecars.save(ctx, name, &definition)
	}
	if err != nil {
		return SidecarResult{}, err
	}

	result, err := sidecars.applyAndReport(ctx, name)
	if deferred || (err == nil && result.Reconciliation == sidecarReconciliationComplete) {
		return result, err
	}
	if err == nil {
		err = fmt.Errorf("sidecar %q cleanup could not be verified", name)
	}
	failures, readErr := config.ReadSidecarState(sidecars.deployment)
	if readErr != nil {
		return result, errors.Join(err, readErr)
	}
	failures[name] = sidecarDiagnostic(err)
	result.LastOperationError = failures[name]

	return result, errors.Join(err, config.WriteSidecarState(sidecars.deployment, failures))
}

// A stopped deployment records intent, and the next start applies it.
func (sidecars *deploymentSidecars) applyAndReport(
	ctx context.Context, name string,
) (SidecarResult, error) {
	deferred, err := sidecars.mutationDeferred()
	if err != nil {
		return SidecarResult{}, err
	}
	var failures []error
	if !deferred {
		document, readErr := config.ReadSidecars(sidecars.deployment)
		failures = append(failures, readErr)
		if readErr == nil {
			failures = append(failures, sidecars.apply(ctx, document))
		}
	}
	result, err := sidecars.status(ctx, name)

	return result, errors.Join(append(failures, err)...)
}

func (sidecars *deploymentSidecars) apply(ctx context.Context, document sidecar.Document) error {
	result, applyErr := sidecars.applySidecars(ctx, document.Desired(), document.Invalid)
	if errors.Is(applyErr, ErrSidecarRestartRequired) {
		applyErr = nil
	}
	if !result.Applied {
		return applyErr
	}
	// An invalid file fails only its own sidecar, not this operation.
	recorded := maps.Clone(result.Failures)
	maps.Copy(recorded, document.Invalid)

	return errors.Join(
		applyErr,
		sidecars.recordFailures(recorded),
		joinSidecarFailures(result.Failures),
	)
}

// knownName rejects a name the deployment has not saved and the catalog does
// not offer, so a typo does not read as a disabled sidecar.
func (sidecars *deploymentSidecars) knownName(name string) error {
	document, err := sidecars.read(name)
	if err != nil {
		return err
	}
	if containsSidecar(document, name) {
		return nil
	}
	failures, err := config.ReadSidecarState(sidecars.deployment)
	if err != nil {
		return err
	}
	if _, pending := failures[name]; pending {
		return nil
	}
	catalog, err := sidecarCatalog(sidecars.templates)
	if err != nil {
		return err
	}
	if _, known := catalog.Entries()[name]; known {
		return nil
	}

	return fmt.Errorf(
		"sidecar %q is not enabled and not in the catalog; supported choices: %s",
		name, strings.Join(slices.Sorted(maps.Keys(catalog.Entries())), ", "),
	)
}

func (sidecars *deploymentSidecars) status(
	ctx context.Context, name string,
) (SidecarResult, error) {
	result := SidecarResult{
		Name:           name,
		State:          "stopped",
		Reconciliation: sidecarReconciliationUnknown,
		Endpoints:      []SidecarEndpoint{},
	}
	document, err := config.ReadSidecars(sidecars.deployment)
	if err != nil {
		return result, err
	}
	result.Enabled = enabledSidecar(document, name)
	failures, err := config.ReadSidecarState(sidecars.deployment)
	if err != nil {
		return result, err
	}
	result.LastOperationError = failures[name]
	if err := sidecars.describe(ctx, name, document, &result); err != nil {
		result.State = slcApplyOutcomeUnknown
		result.Reconciliation = sidecarReconciliationUnknown
		result.Error = err.Error()
	}
	if result.Reconciliation != sidecarReconciliationComplete ||
		result.LastOperationError == "" {
		return result, nil
	}
	delete(failures, name)
	result.LastOperationError = ""

	return result, config.WriteSidecarState(sidecars.deployment, failures)
}

func (sidecars *deploymentSidecars) describe(
	ctx context.Context, name string, document sidecar.Document, result *SidecarResult,
) error {
	initialized, err := sidecars.deploymentInitialized()
	if err != nil || initialized {
		return err
	}
	inspection, err := sidecars.inspectSidecars(ctx, document)
	if err != nil || !inspection.Available {
		return err
	}
	observed := observationsFor(inspection.Sidecars, name)
	for _, observation := range observed {
		result.Running = observation.Running
		result.State, result.ExitCode = observation.State, observation.ExitCode
		if observation.Running {
			result.Endpoints = observation.Endpoints
			result.Health = observation.Health.State
			result.HealthError = observation.Health.Failure
		}
	}
	result.RestartRequired = inspection.RestartRequired
	result.Reconciliation = reconciliation(
		name, document, observed, result, inspection.DatabaseRunning,
	)

	return nil
}

func reconciliation(
	name string,
	document sidecar.Document,
	observed []SidecarObservation,
	result *SidecarResult,
	databaseRunning bool,
) string {
	// Reconciled once nothing of an unwanted sidecar remains.
	definition := document.Sidecars[name]
	if !enabledSidecar(document, name) || !databaseRunning {
		if len(observed) == 0 && len(result.Endpoints) == 0 {
			return sidecarReconciliationComplete
		}

		return sidecarReconciliationPending
	}
	if result.RestartRequired || len(observed) != 1 {
		return sidecarReconciliationPending
	}
	if !observed[0].Running || !observed[0].Matches {
		return sidecarReconciliationPending
	}
	if !endpointsMatch(definition.Container, result.Endpoints) {
		return sidecarReconciliationPending
	}

	return sidecarReconciliationComplete
}

func endpointsMatch(definition sidecar.Container, endpoints []SidecarEndpoint) bool {
	declared := map[string]int{}
	for _, port := range definition.Defaults().Ports {
		if port.HostPort > 0 {
			declared[hostAddress(port.HostIP, port.HostPort)]++
		}
	}
	for _, endpoint := range endpoints {
		declared[hostAddress(endpoint.IP, endpoint.Port)]--
	}
	for _, count := range declared {
		if count != 0 {
			return false
		}
	}

	return true
}

func observationsFor(observations []SidecarObservation, name string) []SidecarObservation {
	matching := make([]SidecarObservation, 0, len(observations))
	for _, observation := range observations {
		if observation.Name == name {
			matching = append(matching, observation)
		}
	}

	return matching
}

func (sidecars *deploymentSidecars) workflowState() (any, error) {
	state, err := config.ReadExasolPersonalState(sidecars.deployment)
	if err != nil {
		return nil, err
	}

	return state.GetWorkflowState()
}

func (sidecars *deploymentSidecars) deploymentInitialized() (bool, error) {
	workflow, err := sidecars.workflowState()
	if err != nil {
		return false, err
	}
	_, initialized := workflow.(*config.WorkflowStateInitialized)

	return initialized, nil
}

// read fails an operation on a sidecar whose saved file is invalid.
func (sidecars *deploymentSidecars) read(name string) (sidecar.Document, error) {
	document, err := config.ReadSidecars(sidecars.deployment)
	if err != nil {
		return sidecar.Document{}, err
	}

	return document, document.Invalid[name]
}

// save deletes the saved file when definition is nil. It keeps the saved
// connection instructions, which name sidecar endpoints, in step with the
// definitions. A deployment that is not running gets them rewritten by its
// next start.
func (sidecars *deploymentSidecars) save(
	ctx context.Context, name string, definition *sidecar.Definition,
) error {
	var err error
	if definition == nil {
		err = config.RemoveSidecar(sidecars.deployment, name)
	} else {
		err = config.WriteSidecar(sidecars.deployment, name, *definition)
	}
	if err != nil {
		return err
	}
	deferred, err := sidecars.mutationDeferred()
	if err != nil || deferred {
		return err
	}
	_, err = os.Stat(sidecars.deployment.ConnectionInstructionsPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	instructions, err := GetConnectionInstructionsText(ctx, sidecars.deployment)
	if err != nil {
		return err
	}

	return writeConnectionInstructionsFile(sidecars.deployment, instructions)
}

func (sidecars *deploymentSidecars) mutationDeferred() (bool, error) {
	workflow, err := sidecars.workflowState()
	if err != nil {
		return false, err
	}
	switch workflow.(type) {
	case *config.WorkflowStateInitialized, *config.WorkflowStateStopped:
		return true, nil
	case *config.WorkflowStateRunning:
		return false, nil
	default:
		return false, errors.New("deployment state does not allow sidecar changes")
	}
}

// Replaces the set, so a converged sidecar stops carrying an old diagnostic.
func (sidecars *deploymentSidecars) recordFailures(perSidecar map[string]error) error {
	failures := make(map[string]string, len(perSidecar))
	for name, failure := range perSidecar {
		failures[name] = sidecarDiagnostic(failure)
	}

	return config.WriteSidecarState(sidecars.deployment, failures)
}

func errorText(err error) string {
	if err == nil {
		return ""
	}

	return err.Error()
}

func containsSidecar(document sidecar.Document, name string) bool {
	_, saved := document.Sidecars[name]

	return saved
}

func enabledSidecar(document sidecar.Document, name string) bool {
	definition, saved := document.Sidecars[name]

	return saved && definition.IsEnabled()
}

// Status keeps the full account; the command prints only the short cause.
func sidecarDiagnostic(failure error) string {
	if startup, ok := errors.AsType[*sidecar.StartupError](failure); ok {
		return startup.Diagnostic
	}

	return failure.Error()
}

// SidecarObservation reports one container; a repeated name surfaces twice.
type SidecarObservation struct {
	Name      string
	Running   bool
	State     string
	ExitCode  int
	Matches   bool
	Endpoints []SidecarEndpoint
	Health    sidecarHealth
}

type SidecarInspection struct {
	// An unavailable host leaves reconciliation undecided, not empty.
	Available       bool
	DatabaseRunning bool
	RestartRequired bool
	Sidecars        []SidecarObservation
}

type SidecarApplyResult struct {
	// False leaves recorded failures alone rather than clearing them unseen.
	Applied  bool
	Failures map[string]error
}

var ErrSidecarsUnsupported = errors.New(
	"sidecars are not supported for this deployment type",
)

type sidecarRuntime interface {
	localinstall.SidecarProvider
	localruntime.PortPublisher
	Status(ctx context.Context) (*localruntime.RuntimeStatus, error)
}

func (sidecars *deploymentSidecars) applySidecars(
	ctx context.Context, desired []sidecar.Definition, invalid map[string]error,
) (SidecarApplyResult, error) {
	running, err := sidecars.runtime.SidecarHostRunning(ctx)
	if err != nil || !running {
		return SidecarApplyResult{}, err
	}
	manager, err := sidecars.runtime.Sidecars(ctx)
	if err != nil {
		return SidecarApplyResult{}, err
	}
	// Only a deployment that will serve sidecars needs the database reachable.
	var unreachable error
	if len(desired) > 0 {
		restart, err := manager.AttachDatabase(ctx)
		if _, unsupported := errors.AsType[*SidecarNetworkUnsupportedError](err); unsupported {
			unreachable, err = err, nil
		}
		if err != nil {
			return SidecarApplyResult{}, err
		}
		if restart {
			return SidecarApplyResult{}, ErrSidecarRestartRequired
		}
	}
	secrets, err := sidecarSecrets(sidecars.deployment)
	if err != nil {
		return SidecarApplyResult{}, err
	}
	result := SidecarApplyResult{Applied: true, Failures: map[string]error{}}
	for _, definition := range desired {
		name := definition.Container.Name
		if unreachable != nil {
			result.Failures[name] = fmt.Errorf("sidecar %q: %w", name, unreachable)

			continue
		}
		if err := manager.Ensure(ctx, definition, secrets); err != nil {
			result.Failures[name] = err
		}
	}
	if err := removeUndesired(ctx, manager, desired, invalid, result.Failures); err != nil {
		return result, err
	}

	unattributed := attributePortConflicts(
		sidecars.publish(ctx, manager, desired, invalid), result.Failures,
	)

	return result, unattributed
}

// attributePortConflicts records each port conflict against the sidecar that
// owns the port and returns the failures no single sidecar owns.
func attributePortConflicts(err error, failures map[string]error) error {
	if err == nil {
		return nil
	}
	causes := []error{err}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		causes = joined.Unwrap()
	}
	var unattributed []error
	for _, cause := range causes {
		conflict, ok := errors.AsType[*sidecar.PortConflictError](cause)
		if !ok {
			unattributed = append(unattributed, cause)

			continue
		}
		if earlier := failures[conflict.Sidecar]; earlier != nil {
			cause = errors.Join(earlier, cause)
		}
		failures[conflict.Sidecar] = cause
	}

	return errors.Join(unattributed...)
}

func (sidecars *deploymentSidecars) inspectSidecars(
	ctx context.Context, document sidecar.Document,
) (SidecarInspection, error) {
	available, err := sidecars.runtime.SidecarHostRunning(ctx)
	if err != nil || !available {
		return SidecarInspection{}, err
	}
	manager, err := sidecars.runtime.Sidecars(ctx)
	if err != nil {
		return SidecarInspection{}, err
	}
	containers, err := manager.List(ctx)
	if err != nil {
		return SidecarInspection{}, err
	}
	opened, err := sidecars.runtime.OpenedPorts(ctx)
	if err != nil {
		return SidecarInspection{}, err
	}
	inspection := SidecarInspection{Available: true, Sidecars: []SidecarObservation{}}
	inspection.RestartRequired, err = manager.DatabaseRestartRequired(ctx)
	if err != nil {
		return SidecarInspection{}, err
	}
	status, err := sidecars.runtime.Status(ctx)
	if err != nil {
		return SidecarInspection{}, err
	}
	inspection.DatabaseRunning = status.Running
	now := time.Now()
	secrets, err := sidecarSecrets(sidecars.deployment)
	if err != nil {
		return SidecarInspection{}, err
	}
	for _, container := range containers {
		observation, err := observeSidecar(
			ctx, manager, container, document, opened, secrets, now,
		)
		if err != nil {
			return SidecarInspection{}, err
		}
		inspection.Sidecars = append(inspection.Sidecars, observation)
	}

	return inspection, nil
}

func observeSidecar(
	ctx context.Context,
	manager *localinstall.SidecarRuntime,
	container localinstall.ContainerListing,
	document sidecar.Document,
	opened []sidecar.PublishedPort,
	secrets sidecar.Secrets,
	now time.Time,
) (SidecarObservation, error) {
	name := container.SidecarName()
	observation := SidecarObservation{
		Name:      name,
		Running:   container.Running(),
		State:     container.State,
		ExitCode:  container.ExitCode,
		Endpoints: []SidecarEndpoint{},
	}
	definition, saved := document.Sidecars[name]
	if observation.Running {
		observation.Endpoints = sidecarEndpoints(
			container, openedFor(opened, name), declarationsFor(definition),
		)
	}
	if !saved {
		return observation, nil
	}
	if observation.Running {
		observation.Health = probeSidecar(ctx, manager, container, definition.Container, now)
	}
	matches, err := manager.Matches(container, definition, secrets)
	observation.Matches = matches

	return observation, err
}

func removeUndesired(
	ctx context.Context,
	manager *localinstall.SidecarRuntime,
	desired []sidecar.Definition,
	invalid, failures map[string]error,
) error {
	containers, err := manager.List(ctx)
	if err != nil {
		return err
	}
	// An invalid file's sidecar is left as it is until the file is fixed.
	kept := slices.Collect(maps.Keys(invalid))
	for _, definition := range desired {
		kept = append(kept, definition.Container.Name)
	}
	for _, name := range ownedNames(containers) {
		if slices.Contains(kept, name) {
			continue
		}
		if failure := manager.Remove(ctx, name); failure != nil {
			failures[name] = failure
			// The container still runs and reads its mounted files.
			kept = append(kept, name)
		}
	}

	return manager.PruneFiles(kept)
}

func (sidecars *deploymentSidecars) publish(
	ctx context.Context, manager *localinstall.SidecarRuntime,
	desired []sidecar.Definition, invalid map[string]error,
) error {
	// A runtime whose containers bind on the user's machine opens nothing.
	containers, err := manager.List(ctx)
	if err != nil {
		return err
	}
	bound := boundContainerPorts(containers)
	// Opening replaces the whole set, so an invalid file's sidecar keeps its ports.
	opened, err := sidecars.runtime.OpenedPorts(ctx)
	if err != nil {
		return err
	}
	ports := []sidecar.PublishedPort{}
	for _, port := range opened {
		if invalid[port.Sidecar] != nil {
			ports = append(ports, port)
		}
	}
	for _, definition := range desired {
		container := definition.Container
		for index, port := range container.Defaults().Ports {
			if port.HostPort == 0 {
				continue
			}
			ports = append(ports, sidecar.PublishedPort{
				Sidecar: container.Name, Index: index, Name: port.Name,
				HostIP: port.HostIP, HostPort: port.HostPort,
				RuntimePort: bound[sidecarPortKey{container.Name, port.ContainerPort}],
			})
		}
	}

	return sidecars.runtime.OpenPorts(ctx, ports)
}

func ownedNames(containers []localinstall.ContainerListing) []string {
	var names []string
	for _, container := range containers {
		if name := container.SidecarName(); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}

	return names
}

func openedFor(opened []sidecar.PublishedPort, name string) []sidecar.PublishedPort {
	if opened == nil {
		return nil
	}
	ports := make([]sidecar.PublishedPort, 0, len(opened))
	for _, port := range opened {
		if port.Sidecar == name {
			ports = append(ports, port)
		}
	}

	return ports
}

type sidecarPortKey struct {
	sidecar       string
	containerPort int
}

func boundContainerPorts(containers []localinstall.ContainerListing) map[sidecarPortKey]int {
	bound := map[sidecarPortKey]int{}
	for _, container := range containers {
		if !container.Running() {
			continue
		}
		for _, port := range container.Ports {
			key := sidecarPortKey{container.SidecarName(), port.ContainerPort}
			if port.HostPort > 0 && bound[key] == 0 {
				bound[key] = port.HostPort
			}
		}
	}

	return bound
}

func hostAddress(hostIP string, hostPort int) string {
	return net.JoinHostPort(hostIP, strconv.Itoa(hostPort))
}

// A direct binding and a forwarded one both report the host address. A port
// the sidecar keeps internal has none.
type endpointDeclarations map[string]sidecar.Endpoint

// Defaults supply the host IP the observed binding reports.
func declarationsFor(definition sidecar.Definition) endpointDeclarations {
	declarations := make(endpointDeclarations, len(definition.Endpoints))
	container := definition.Container.Defaults()
	for _, endpoint := range definition.Endpoints {
		for _, port := range container.Ports {
			if port.Name == endpoint.Port && port.HostPort > 0 {
				declarations[hostAddress(port.HostIP, port.HostPort)] = endpoint
			}
		}
	}

	return declarations
}

// A virtual machine forwards a declared host port to one it assigns itself, so
// the observed address is the reachable one.
func (declarations endpointDeclarations) endpoint(hostIP string, hostPort int) SidecarEndpoint {
	address := hostAddress(hostIP, hostPort)
	endpoint := SidecarEndpoint{IP: hostIP, Port: hostPort}
	declaration, declared := declarations[address]
	if !declared {
		return endpoint
	}
	endpoint.URL = (&url.URL{
		Scheme: declaration.Scheme,
		Host:   address,
		Path:   declaration.Path,
	}).String()

	return endpoint
}

func sidecarEndpoints(
	container localinstall.ContainerListing,
	published []sidecar.PublishedPort,
	declarations endpointDeclarations,
) []SidecarEndpoint {
	// Opened endpoints replace the bindings that stay behind the boundary, so a
	// runtime that forwards ports reports only the forwards it opened.
	endpoints := []SidecarEndpoint{}
	if published != nil {
		for _, port := range published {
			endpoints = append(endpoints, declarations.endpoint(port.HostIP, port.HostPort))
		}

		return endpoints
	}
	for _, port := range container.Ports {
		if port.HostPort > 0 {
			endpoints = append(endpoints, declarations.endpoint(port.HostIP, port.HostPort))
		}
	}

	return endpoints
}

func removeSidecarState(deployment config.DeploymentDir) error {
	err := os.Remove(deployment.SidecarStatePath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	return err
}

func runtimeSidecars(selected localruntime.Runtime) *deploymentSidecars {
	return &deploymentSidecars{deployment: selected.Deployment(), runtime: selected}
}

func reconcileRuntimeSidecars(
	ctx context.Context, selected localruntime.Runtime,
) (map[string]error, error) {
	return runtimeSidecars(selected).reconcile(ctx, false)
}

func cleanupRuntimeSidecars(
	ctx context.Context, selected localruntime.Runtime,
) (map[string]error, error) {
	return runtimeSidecars(selected).reconcile(ctx, true)
}

func reconcileRunningSidecars(ctx context.Context, deployment config.DeploymentDir) error {
	if !isLocalDeployment(deployment) {
		return nil
	}
	selected, err := newLocalRuntime(ctx, deployment)
	if err != nil {
		return err
	}
	failures, err := runtimeSidecars(selected).reconcile(ctx, false)

	return errors.Join(err, joinSidecarFailures(failures))
}

func cleanupStoppedSidecars(ctx context.Context, deployment config.DeploymentDir) error {
	if !isLocalDeployment(deployment) {
		return nil
	}
	state, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		return err
	}
	workflow, err := state.GetWorkflowState()
	if err != nil {
		return err
	}
	if _, stopped := workflow.(*config.WorkflowStateStopped); !stopped {
		return nil
	}
	operations, err := newDeploymentSidecars(ctx, deployment, nil)
	if err != nil {
		return err
	}
	failures, err := operations.reconcile(ctx, true)
	if err := errors.Join(err, joinSidecarFailures(failures)); err != nil {
		return fmt.Errorf("sidecar cleanup: %w", err)
	}

	return nil
}

func sidecarsUntouched(deployment config.DeploymentDir) (bool, error) {
	for _, path := range []string{
		deployment.SidecarsPath(), deployment.LegacySidecarsPath(),
		deployment.SidecarStatePath(),
	} {
		switch _, err := os.Stat(path); {
		case err == nil:
			return false, nil
		case !errors.Is(err, os.ErrNotExist):
			return false, err
		}
	}

	return true, nil
}

func (sidecars *deploymentSidecars) reconcile(
	ctx context.Context, cleanup bool,
) (map[string]error, error) {
	untouched, err := sidecarsUntouched(sidecars.deployment)
	if err != nil || untouched {
		return nil, err
	}
	document, err := config.ReadSidecars(sidecars.deployment)
	if err != nil && !cleanup {
		return nil, err
	}
	desired := document.Desired()
	if cleanup {
		desired, document.Invalid = nil, nil
	}
	result, applyErr := sidecars.applySidecars(ctx, desired, document.Invalid)
	if applyErr != nil {
		return sidecars.recordDefinitionFailures(document, applyErr)
	}
	if !result.Applied {
		return map[string]error{}, nil
	}
	maps.Copy(result.Failures, document.Invalid)

	return result.Failures, sidecars.recordFailures(result.Failures)
}

// Status reports a cause against each affected sidecar.
func (sidecars *deploymentSidecars) recordDefinitionFailures(
	document sidecar.Document,
	failure error,
) (map[string]error, error) {
	desired := document.Desired()
	if len(desired) == 0 {
		return nil, failure
	}
	perSidecar := make(map[string]error, len(desired))
	for _, definition := range desired {
		perSidecar[definition.Container.Name] = failure
	}

	return perSidecar, sidecars.recordFailures(perSidecar)
}

// A value the deployment cannot supply yet is omitted, so an optional
// reference to it drops instead of resolving to nothing.
func sidecarSecrets(deployment config.DeploymentDir) (sidecar.Secrets, error) {
	database := sidecar.Secret{
		"host": {Value: sidecar.DatabaseAlias},
		"port": {Value: strconv.Itoa(sidecar.DatabasePort)},
	}
	if _, err := os.Stat(deployment.NodeDetailsPath()); err == nil {
		info, err := config.ReadDeploymentInfo(deployment)
		if err != nil {
			return nil, err
		}
		if info.Connection != nil {
			database["username"] = sidecar.SecretValue{
				Value: cmp.Or(info.Connection.Username, "sys"),
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if _, err := os.Stat(deployment.SecretsPath()); err == nil {
		secrets, err := config.ReadSecrets(deployment)
		if err != nil {
			return nil, err
		}
		database[sidecar.DatabasePasswordKey] = sidecar.SecretValue{
			Value: secrets.DbPassword, Sensitive: true,
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	return sidecar.Secrets{sidecar.DatabaseSecret: database}, nil
}
