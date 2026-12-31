/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"slices"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
	"github.com/pranjalbareth/runway/internal/activity"
	"github.com/pranjalbareth/runway/internal/plan"
)

// Usage is printed by `kubectl runway help`.
const Usage = `Manage Runway environments.

Usage:
  kubectl runway templates                What you can choose from
  kubectl runway create NAME --template T [--ttl 8h] [options] [--wait]
  kubectl runway list [--all]             Your environments, soonest to expire first
  kubectl runway describe NAME            Status, expiry and how to reach it
  kubectl runway extend NAME DURATION     Add time, for example: extend pr-1423 4h
  kubectl runway set NAME [options]       Change a running environment
  kubectl runway delete NAME              End it now
  kubectl runway activity [NAME] [-f]     What Runway did, for whom and why
  kubectl runway archive [RECORD] [--logs]  Environments that ended in the last 30 days
  kubectl runway connections [--cloud mockcloud|aws|none]
                                          What Runway depends on, and whether it works

Options for create and set:
  --size NAME                    A size from the template
  --public-url                   Give it a public address (--public-url=false removes it)
  --addons bucket,queue          Add-ons the template allows
  --image COMPONENT=IMAGE        Can be repeated, as can the next two
  --replicas COMPONENT=NUMBER
  --env COMPONENT:NAME=VALUE     COMPONENT:NAME- removes it. Not for secrets

Options for every command:
  --as USER                      Act as somebody else, if you are allowed to
  --dry-run                      Ask the cluster to check a change without making it
`

// pollEvery is how often a followed log is read again. Reading one small
// object each second is simpler than a watch and needs no reconnecting.
const pollEvery = time.Second

// App runs one command. Everything outside the process is a field, so tests
// can replace it.
type App struct {
	// Connect returns a client, acting as another user if as is not empty.
	Connect func(as string) (client.Client, error)
	Out     io.Writer
	Now     func() time.Time

	kube   client.Client
	dryRun bool
}

// Run is the whole plugin.
func (a *App) Run(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "help" || slices.Contains(args, "-h") || slices.Contains(args, "--help") {
		_, err := fmt.Fprint(a.Out, Usage)
		return err
	}
	commands := map[string]func(context.Context, *flag.FlagSet, []string) error{
		"templates": a.templates, "create": a.create, "list": a.list, "describe": a.describe, "extend": a.extend,
		"set": a.set, "delete": a.remove, "activity": a.activity, "archive": a.archive,
		"connections": a.connections,
	}
	command, ok := commands[args[0]]
	if !ok {
		return fmt.Errorf("unknown command %q\n\n%s", args[0], Usage)
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(io.Discard) // errors are returned and printed once
	return command(ctx, fs, args[1:])
}

// parse reads flags wherever they stand, checks the number of other arguments
// and connects.
func (a *App) parse(fs *flag.FlagSet, args []string, least, most int, usage string) ([]string, error) {
	as := fs.String("as", "", "user to act as")
	fs.BoolVar(&a.dryRun, "dry-run", false, "check only")
	var rest []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, fmt.Errorf("%w\nusage: kubectl runway %s", err, usage)
		}
		if fs.NArg() == 0 {
			break
		}
		// The flag package stops at the first argument that is not a flag.
		rest, args = append(rest, fs.Arg(0)), fs.Args()[1:]
	}
	if len(rest) < least || len(rest) > most {
		return nil, fmt.Errorf("usage: kubectl runway %s", usage)
	}
	kube, err := a.Connect(*as)
	if err != nil {
		return nil, err
	}
	if a.dryRun {
		kube = client.NewDryRunClient(kube)
	}
	a.kube = kube
	return rest, nil
}

func (a *App) say(format string, args ...any) {
	if a.dryRun {
		format = "Dry run, nothing changed: " + format
	}
	_, _ = fmt.Fprintf(a.Out, format+"\n", args...)
}

func (a *App) templates(ctx context.Context, fs *flag.FlagSet, args []string) error {
	if _, err := a.parse(fs, args, 0, 0, "templates"); err != nil {
		return err
	}
	var templates runwayv1alpha1.EnvironmentTemplateList
	if err := a.kube.List(ctx, &templates); err != nil {
		return err
	}
	return PrintTemplates(a.Out, templates.Items)
}

func (a *App) create(ctx context.Context, fs *flag.FlagSet, args []string) error {
	const usage = "create NAME --template TEMPLATE [--ttl 8h] [options] [--wait]"
	template := fs.String("template", "", "template to use")
	ttl := fs.Duration("ttl", 0, "how long it may live")
	wait := fs.Bool("wait", false, "print activity until it is ready")
	timeout := fs.Duration("timeout", 10*time.Minute, "how long --wait waits")
	var options request
	options.register(fs)
	rest, err := a.parse(fs, args, 1, 1, usage)
	if err != nil {
		return err
	}
	if *template == "" {
		return fmt.Errorf("--template is missing; `kubectl runway templates` lists them\nusage: kubectl runway %s", usage)
	}
	env := &runwayv1alpha1.Environment{}
	env.Name = rest[0]
	env.Spec.Template = *template
	env.Spec.TTL.Duration = *ttl // zero lets the webhook fill in the default
	if err := options.apply(&env.Spec); err != nil {
		return err
	}
	if err := a.kube.Create(ctx, env); err != nil {
		return err
	}
	a.say("%s was accepted and will live for %s.", env.Name, activity.Short(env.Spec.TTL.Duration))
	if a.dryRun {
		tmpl := &runwayv1alpha1.EnvironmentTemplate{}
		if err := a.kube.Get(ctx, types.NamespacedName{Name: *template}, tmpl); err != nil {
			return err
		}
		p, err := plan.Resolve(env, tmpl)
		if err != nil {
			return err
		}
		return PrintPreview(a.Out, p.Preview(env.Name))
	}
	if !*wait {
		_, err := fmt.Fprintf(a.Out, "Watch it with: kubectl runway activity %s -f\n", env.Name)
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	ready := false
	err = a.follow(ctx, func(ctx context.Context) (*runwayv1alpha1.EnvironmentRecord, error) {
		return a.record(ctx, activity.RecordName(env))
	}, func(e runwayv1alpha1.LogEntry) bool {
		ready = ready || (e.Action == runwayv1alpha1.ActionReady && e.Object.Kind == "Environment")
		return ready
	})
	if err != nil {
		return err
	}
	if !ready {
		return fmt.Errorf("%s ended before it was ready", env.Name)
	}
	// The controller writes the log first and the status right after it.
	for range 10 {
		if err := a.kube.Get(ctx, types.NamespacedName{Name: env.Name}, env); err != nil {
			return err
		}
		if env.Status.Phase == runwayv1alpha1.PhaseReady {
			break
		}
		time.Sleep(pollEvery)
	}
	return a.show(ctx, env.Name)
}

func (a *App) list(ctx context.Context, fs *flag.FlagSet, args []string) error {
	all := fs.Bool("all", false, "everybody's environments")
	if _, err := a.parse(fs, args, 0, 0, "list [--all]"); err != nil {
		return err
	}
	user := ""
	if !*all {
		// Ask the API server who we are, the same identity the webhook
		// recorded as owner.
		review := &authenticationv1.SelfSubjectReview{}
		if err := a.kube.Create(ctx, review); err != nil {
			return fmt.Errorf("finding out who you are: %w", err)
		}
		user = review.Status.UserInfo.Username
	}
	var envs runwayv1alpha1.EnvironmentList
	if err := a.kube.List(ctx, &envs); err != nil {
		return err
	}
	return PrintList(a.Out, Mine(envs.Items, user), *all, a.Now())
}

func (a *App) get(ctx context.Context, name string) (*runwayv1alpha1.Environment, error) {
	env := &runwayv1alpha1.Environment{}
	return env, a.kube.Get(ctx, types.NamespacedName{Name: name}, env)
}

func (a *App) extend(ctx context.Context, fs *flag.FlagSet, args []string) error {
	rest, err := a.parse(fs, args, 2, 2, "extend NAME DURATION")
	if err != nil {
		return err
	}
	env, err := a.get(ctx, rest[0])
	if err != nil {
		return err
	}
	ttl, err := Extended(env.Spec.TTL.Duration, rest[1])
	if err != nil {
		return err
	}
	patch := client.MergeFrom(env.DeepCopy())
	env.Spec.TTL.Duration = ttl
	if err := a.kube.Patch(ctx, env, patch); err != nil {
		return err
	}
	a.say("%s now lives %s from creation, until %s.", env.Name, ttl, env.CreationTimestamp.Add(ttl).Local().Format("Mon 15:04"))
	return nil
}

func (a *App) set(ctx context.Context, fs *flag.FlagSet, args []string) error {
	var options request
	options.register(fs)
	rest, err := a.parse(fs, args, 1, 1, "set NAME [options]")
	if err != nil {
		return err
	}
	if len(options) == 0 {
		return errors.New("nothing to change; for example: kubectl runway set pr-1423 --replicas web=2")
	}
	env, err := a.get(ctx, rest[0])
	if err != nil {
		return err
	}
	if err := options.apply(&env.Spec); err != nil {
		return err
	}
	// An update carries the version we read, so an edit made in between is
	// refused instead of overwritten.
	if err := a.kube.Update(ctx, env); err != nil {
		return err
	}
	a.say("%s was changed. Watch it with: kubectl runway activity %s -f", env.Name, env.Name)
	return nil
}

func (a *App) remove(ctx context.Context, fs *flag.FlagSet, args []string) error {
	rest, err := a.parse(fs, args, 1, 1, "delete NAME")
	if err != nil {
		return err
	}
	env, err := a.get(ctx, rest[0])
	if err != nil {
		return err
	}
	if err := RequestDelete(ctx, a.kube, env); err != nil {
		return err
	}
	a.say("%s is being deleted. Its log stays for 30 days: kubectl runway archive", env.Name)
	return nil
}

// RequestDelete says who is asking and then deletes. A DELETE carries no name
// that Runway could see later, but an update does: the webhook turns the
// annotation into the authenticated user.
func RequestDelete(ctx context.Context, kube client.Client, env *runwayv1alpha1.Environment) error {
	patch := client.MergeFrom(env.DeepCopy())
	if env.Annotations == nil {
		env.Annotations = map[string]string{}
	}
	env.Annotations[runwayv1alpha1.AnnotationDeleteRequested] = "true"
	if err := kube.Patch(ctx, env, patch); err != nil {
		return err
	}
	return kube.Delete(ctx, env)
}

func (a *App) describe(ctx context.Context, fs *flag.FlagSet, args []string) error {
	rest, err := a.parse(fs, args, 1, 1, "describe NAME")
	if err != nil {
		return err
	}
	return a.show(ctx, rest[0])
}

func (a *App) show(ctx context.Context, name string) error {
	env, err := a.get(ctx, name)
	if err != nil {
		return err
	}
	line := func(label, format string, args ...any) {
		_, _ = fmt.Fprintf(a.Out, "%-11s "+format+"\n", append([]any{label}, args...)...)
	}
	line("Name:", "%s", env.Name)
	line("Owner:", "%s", env.Spec.Owner)
	line("Template:", "%s", env.Spec.Template)
	line("Phase:", "%s", env.Status.Phase)
	for _, c := range env.Status.Conditions {
		line(c.Type+":", "%s (%s)", c.Status, c.Message)
	}
	if env.Status.ExpiresAt != nil {
		expires := env.Status.ExpiresAt.Time
		line("Expires:", "%s (%s left)", expires.Local().Format(time.RFC1123), Left(expires, a.Now()))
	}
	if env.Status.ExternalURL != "" {
		line("Public URL:", "%s", env.Status.ExternalURL)
	}
	for _, addon := range env.Status.Addons {
		state := "ready"
		if !addon.Ready {
			state = "not ready: " + addon.Message
		}
		line("Add-on:", "%s on %s, %s. Details are in Secret %s", addon.Name, addon.Backend, state, addon.SecretName)
	}
	if env.Status.Namespace == "" {
		return nil
	}
	line("Namespace:", "%s", env.Status.Namespace)
	line("URL:", "%s", env.Status.URL)
	tmpl := &runwayv1alpha1.EnvironmentTemplate{}
	if err := a.kube.Get(ctx, types.NamespacedName{Name: env.Spec.Template}, tmpl); err != nil {
		return client.IgnoreNotFound(err)
	}
	p, err := plan.Resolve(env, tmpl)
	if err != nil {
		return nil // the condition above already says so
	}
	for _, c := range p.Components {
		line("Reach "+c.Name+":", "kubectl port-forward -n %s service/%s 8080:%d", env.Status.Namespace, c.Name, c.Port)
	}
	return nil
}

func (a *App) record(ctx context.Context, name string) (*runwayv1alpha1.EnvironmentRecord, error) {
	rec := &runwayv1alpha1.EnvironmentRecord{}
	return rec, a.kube.Get(ctx, types.NamespacedName{Name: name}, rec)
}

// newestRecord finds the log of the environment called name. A name can be
// used again, so there may be several; the newest is the one people mean.
func (a *App) newestRecord(ctx context.Context, name string) (*runwayv1alpha1.EnvironmentRecord, error) {
	var records runwayv1alpha1.EnvironmentRecordList
	if err := a.kube.List(ctx, &records); err != nil {
		return nil, err
	}
	var newest *runwayv1alpha1.EnvironmentRecord
	for i := range records.Items {
		r := &records.Items[i]
		if r.Spec.Environment == name && (newest == nil || newest.Spec.Created.Before(&r.Spec.Created)) {
			newest = r
		}
	}
	if newest == nil {
		return nil, fmt.Errorf("there is no activity log for %q", name)
	}
	return newest, nil
}

func (a *App) activity(ctx context.Context, fs *flag.FlagSet, args []string) error {
	follow := fs.Bool("f", false, "keep printing new entries")
	rest, err := a.parse(fs, args, 0, 1, "activity [NAME] [-f]")
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		if *follow {
			return errors.New("-f follows one environment; name it: kubectl runway activity NAME -f")
		}
		var records runwayv1alpha1.EnvironmentRecordList
		if err := a.kube.List(ctx, &records); err != nil {
			return err
		}
		PrintAll(a.Out, records.Items)
		return nil
	}
	rec, err := a.newestRecord(ctx, rest[0])
	if err != nil {
		return err
	}
	if !*follow {
		for _, e := range rec.Spec.Entries {
			PrintEntry(a.Out, e, "")
		}
		return nil
	}
	return a.follow(ctx, func(ctx context.Context) (*runwayv1alpha1.EnvironmentRecord, error) {
		return a.record(ctx, rec.Name)
	}, func(runwayv1alpha1.LogEntry) bool { return false })
}

// follow prints entries as they appear, until done says so or the log is closed.
func (a *App) follow(ctx context.Context, read func(context.Context) (*runwayv1alpha1.EnvironmentRecord, error), done func(runwayv1alpha1.LogEntry) bool) error {
	var printed int64
	for {
		rec, err := read(ctx)
		switch {
		case apierrors.IsNotFound(err): // the controller has not written it yet
		case err != nil:
			return err
		default:
			for _, e := range rec.Spec.Entries {
				if e.ID <= printed {
					continue
				}
				printed = e.ID
				PrintEntry(a.Out, e, "")
				if done(e) {
					return nil
				}
			}
			if rec.Spec.Ended != nil {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return errors.New("gave up waiting; Runway is still working on it")
			}
			return nil // Ctrl-C is the normal way to stop following
		case <-time.After(pollEvery):
		}
	}
}

func (a *App) archive(ctx context.Context, fs *flag.FlagSet, args []string) error {
	logs := fs.Bool("logs", false, "print the saved container logs")
	rest, err := a.parse(fs, args, 0, 1, "archive [RECORD] [--logs]")
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		var records runwayv1alpha1.EnvironmentRecordList
		if err := a.kube.List(ctx, &records); err != nil {
			return err
		}
		return PrintArchive(a.Out, records.Items)
	}
	rec, err := a.record(ctx, rest[0])
	if apierrors.IsNotFound(err) {
		rec, err = a.newestRecord(ctx, rest[0]) // the environment's own name works too
	}
	if err != nil {
		return err
	}
	if !*logs {
		PrintRecord(a.Out, rec)
		return nil
	}
	if rec.Spec.LogsSecret == "" {
		return fmt.Errorf("no container logs were saved for %s", rec.Name)
	}
	secret := &corev1.Secret{}
	if err := a.kube.Get(ctx, types.NamespacedName{Namespace: rec.Spec.LogsNamespace, Name: rec.Spec.LogsSecret}, secret); err != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(secret.Data)) {
		if component, isLog := activity.ComponentOfLog(key); isLog {
			_, _ = fmt.Fprintf(a.Out, "==> %s <==\n%s\n", component, secret.Data[key])
		}
	}
	return nil
}

// connections shows what Runway depends on. With --cloud it chooses where the
// buckets, queues, tables and topics of new environments are created. RBAC allows that only
// to admins.
func (a *App) connections(ctx context.Context, fs *flag.FlagSet, args []string) error {
	cloud := fs.String("cloud", "", "where new buckets, queues, tables and topics are created")
	if _, err := a.parse(fs, args, 0, 0, "connections [--cloud mockcloud|aws|none]"); err != nil {
		return err
	}
	c := &runwayv1alpha1.Connections{}
	if err := a.kube.Get(ctx, types.NamespacedName{Name: runwayv1alpha1.ConnectionsName}, c); err != nil {
		return err
	}
	if *cloud == "" {
		return PrintConnections(a.Out, c, a.Now())
	}
	patch := client.MergeFrom(c.DeepCopy())
	c.Spec.CloudBackend = runwayv1alpha1.CloudBackend(*cloud)
	if err := a.kube.Patch(ctx, c, patch); err != nil {
		return err
	}
	a.say("New environments use %s for buckets, queues, tables and topics. Existing ones stay where they are.", *cloud)
	if c.Spec.CloudBackend == runwayv1alpha1.CloudAWS {
		a.say("AWS costs money.")
	}
	return nil
}
