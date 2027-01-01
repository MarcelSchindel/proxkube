package appbackup

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// setup.go – the half that runs on the user's computer.

// Plan is everything the user has decided.
type Plan struct {
	Settings Settings
	Password string
	// S3
	AccessKey, SecretKey, Region string
	// SFTP
	SSHKey, KnownHosts string
	Schedule           string
	TimeZone           string
}

func (p Plan) secret() (map[string][]byte, error) {
	b, err := json.Marshal(p.Settings)
	if err != nil {
		return nil, err
	}
	d := map[string][]byte{settingsKey: b, "RESTIC_REPOSITORY": []byte(p.Settings.Target.Repo), "RESTIC_PASSWORD": []byte(p.Password)}
	switch p.Settings.Target.Kind {
	case S3:
		d["AWS_ACCESS_KEY_ID"], d["AWS_SECRET_ACCESS_KEY"] = []byte(p.AccessKey), []byte(p.SecretKey)
		if p.Region != "" {
			d["AWS_DEFAULT_REGION"] = []byte(p.Region)
		}
	case SFTP:
		d["ssh-key"], d["known-hosts"] = []byte(p.SSHKey), []byte(p.KnownHosts)
	}
	return d, nil
}

type rule = rbacv1.PolicyRule

func rules(groups, resources, verbs string) rule {
	return rule{APIGroups: strings.Split(groups, ","), Resources: strings.Split(resources, ","), Verbs: strings.Split(verbs, ",")}
}

// Setup installs the backup, or changes it. The schedule stays off until
// Prepare has worked, see Enable.
func Setup(ctx context.Context, c kubernetes.Interface, p Plan) error {
	l := map[string]string{"app.kubernetes.io/managed-by": "proxkube", "app.kubernetes.io/name": "proxkube-backup"}
	meta := func(name, ns string) metav1.ObjectMeta {
		return metav1.ObjectMeta{Name: name, Namespace: ns, Labels: l}
	}
	nsl := map[string]string{"pod-security.kubernetes.io/enforce": "baseline"}
	for k, v := range l {
		nsl[k] = v
	}
	data, err := p.secret()
	if err != nil {
		return err
	}
	sa := []rbacv1.Subject{{Kind: "ServiceAccount", Name: account, Namespace: Namespace}}
	err = errors.Join(
		put(ctx, c.CoreV1().Namespaces(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: Namespace, Labels: nsl}}),
		put(ctx, c.CoreV1().ServiceAccounts(Namespace), &corev1.ServiceAccount{ObjectMeta: meta(account, Namespace)}),
		put(ctx, c.CoreV1().Secrets(Namespace), &corev1.Secret{ObjectMeta: meta(targetSecret, Namespace), Data: data}),
		put(ctx, c.RbacV1().ClusterRoles(), &rbacv1.ClusterRole{ObjectMeta: meta(account, ""), Rules: []rule{rules("", "namespaces", "get")}}),
		put(ctx, c.RbacV1().ClusterRoleBindings(), &rbacv1.ClusterRoleBinding{ObjectMeta: meta(account, ""), RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: account}, Subjects: sa}),
		// in the namespaces of the chosen apps only
		put(ctx, c.RbacV1().ClusterRoles(), &rbacv1.ClusterRole{ObjectMeta: meta(appRole, ""), Rules: []rule{
			rules("", "pods,persistentvolumeclaims", "get,list"), rules("", "secrets", "get,list,create,update,delete"),
			rules("apps", "deployments,statefulsets", "get,list,patch"), rules("batch", "jobs", "get,list,create,delete")}}),
		put(ctx, c.RbacV1().Roles(Namespace), &rbacv1.Role{ObjectMeta: meta(account, Namespace), Rules: []rule{rules("", "secrets,configmaps", "get,create,update")}}),
		put(ctx, c.RbacV1().RoleBindings(Namespace), &rbacv1.RoleBinding{ObjectMeta: meta(account, Namespace), RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: account}, Subjects: sa}),
	)
	if err != nil {
		return err
	}
	if err := bind(ctx, c, p.Settings.Apps); err != nil {
		return err
	}
	return put(ctx, c.BatchV1().CronJobs(Namespace), cronJob(p, meta(cronName, Namespace)))
}

// bind lets the runner work in the namespaces of these apps and no others.
func bind(ctx context.Context, c kubernetes.Interface, apps []string) error {
	l := map[string]string{"app.kubernetes.io/managed-by": "proxkube", "app.kubernetes.io/name": "proxkube-backup"}
	old, err := c.RbacV1().RoleBindings("").List(ctx, metav1.ListOptions{LabelSelector: "app.kubernetes.io/name=proxkube-backup"})
	if err != nil {
		return err
	}
	for _, b := range old.Items {
		if b.Name == appRole && !slices.Contains(apps, b.Namespace) {
			err = errors.Join(err, c.RbacV1().RoleBindings(b.Namespace).Delete(ctx, b.Name, metav1.DeleteOptions{}))
			_ = c.NetworkingV1().NetworkPolicies(b.Namespace).Delete(ctx, appRole, metav1.DeleteOptions{})
		}
	}
	for _, a := range apps {
		perr := put(ctx, c.RbacV1().RoleBindings(a), &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: appRole, Namespace: a, Labels: l},
			RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: appRole}, Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: account, Namespace: Namespace}}})
		if perr == nil { // only matters where nothing may go out
			perr = put(ctx, c.NetworkingV1().NetworkPolicies(a), &netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: appRole, Namespace: a, Labels: l},
				Spec: netv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{ours: "true"}}, PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeEgress}, Egress: []netv1.NetworkPolicyEgressRule{{}}}})
		}
		if !k8serrors.IsNotFound(perr) && !k8serrors.HasStatusCause(perr, corev1.NamespaceTerminatingCause) { // it is being removed right now
			err = errors.Join(err, perr)
		}
	}
	return err
}

func podSpec(s Settings, args ...string) corev1.PodSpec {
	pod := corev1.PodSpec{RestartPolicy: corev1.RestartPolicyNever, ServiceAccountName: account, TerminationGracePeriodSeconds: ptr(int64(120)),
		Containers: []corev1.Container{{Name: "backup", Image: s.Image, ImagePullPolicy: pullPolicy(s.Image), Args: args, Env: resticEnv(targetSecret),
			Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{"cpu": resource.MustParse("20m"), "memory": resource.MustParse("64Mi")}},
			SecurityContext: &corev1.SecurityContext{RunAsUser: ptr(int64(0)), SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}, AllowPrivilegeEscalation: ptr(false),
				Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}, Add: []corev1.Capability{"DAC_OVERRIDE"}}}}}}
	attachTarget(&pod, targetSecret, s.Target)
	return pod
}

func jobSpecFor(s Settings, args ...string) batchv1.JobSpec {
	return batchv1.JobSpec{BackoffLimit: ptr(int32(3)), TTLSecondsAfterFinished: ptr(int32(24 * 3600)),
		// a backup that says what is wrong is not repeated at once. One that was cut
		// off is: it may have left an app stopped
		PodFailurePolicy: &batchv1.PodFailurePolicy{Rules: []batchv1.PodFailurePolicyRule{
			{Action: batchv1.PodFailurePolicyActionIgnore, OnPodConditions: []batchv1.PodFailurePolicyOnPodConditionsPattern{{Type: corev1.DisruptionTarget, Status: corev1.ConditionTrue}}},
			{Action: batchv1.PodFailurePolicyActionFailJob, OnExitCodes: &batchv1.PodFailurePolicyOnExitCodesRequirement{Operator: batchv1.PodFailurePolicyOnExitCodesOpIn, Values: []int32{1}}}}},
		Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app.kubernetes.io/name": "proxkube-backup"}}, Spec: podSpec(s, args...)}}
}

func cronJob(p Plan, m metav1.ObjectMeta) *batchv1.CronJob {
	cj := &batchv1.CronJob{ObjectMeta: m, Spec: batchv1.CronJobSpec{Schedule: p.Schedule, Suspend: ptr(true), ConcurrencyPolicy: batchv1.ForbidConcurrent,
		StartingDeadlineSeconds:    ptr(int64(6 * 3600)), // the cluster was off at that time
		SuccessfulJobsHistoryLimit: ptr(int32(1)), FailedJobsHistoryLimit: ptr(int32(2)), JobTemplate: batchv1.JobTemplateSpec{Spec: jobSpecFor(p.Settings, "run")}}}
	if p.TimeZone != "" {
		cj.Spec.TimeZone = &p.TimeZone
	}
	return cj
}

// Enable turns the schedule on or off.
func Enable(ctx context.Context, c kubernetes.Interface, on bool) error {
	cj, err := c.BatchV1().CronJobs(Namespace).Get(ctx, cronName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	cj.Spec.Suspend = ptr(!on)
	_, err = c.BatchV1().CronJobs(Namespace).Update(ctx, cj, metav1.UpdateOptions{})
	return err
}

// Remove takes everything out of the cluster. The backups themselves stay.
func Remove(ctx context.Context, c kubernetes.Interface) error {
	err := bind(ctx, c, nil)
	for _, e := range []error{c.RbacV1().ClusterRoleBindings().Delete(ctx, account, metav1.DeleteOptions{}), c.RbacV1().ClusterRoles().Delete(ctx, account, metav1.DeleteOptions{}),
		c.RbacV1().ClusterRoles().Delete(ctx, appRole, metav1.DeleteOptions{}), c.CoreV1().Namespaces().Delete(ctx, Namespace, metav1.DeleteOptions{})} {
		if !k8serrors.IsNotFound(e) {
			err = errors.Join(err, e)
		}
	}
	return err
}

// State is what the pages show.
type State struct {
	Set      bool     `json:"set"`
	On       bool     `json:"on"`
	Schedule string   `json:"schedule,omitempty"`
	Running  bool     `json:"running"`
	Settings Settings `json:"settings"`
	Last     Result   `json:"last"`
}

// GetState reads the setup and the last result from the cluster.
func GetState(ctx context.Context, c kubernetes.Interface) (State, error) {
	var s State
	cj, err := c.BatchV1().CronJobs(Namespace).Get(ctx, cronName, metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	s.Set, s.On, s.Schedule = true, cj.Spec.Suspend == nil || !*cj.Spec.Suspend, cj.Spec.Schedule
	sec, err := c.CoreV1().Secrets(Namespace).Get(ctx, targetSecret, metav1.GetOptions{})
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(sec.Data[settingsKey], &s.Settings); err != nil {
		return s, err
	}
	jobs, err := c.BatchV1().Jobs(Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return s, err
	}
	for _, j := range jobs.Items {
		s.Running = s.Running || j.Status.Active > 0
	}
	s.Last, err = ReadResult(ctx, c)
	return s, err
}

// SetApps changes which apps are saved.
func SetApps(ctx context.Context, c kubernetes.Interface, apps []string) error {
	sec, err := c.CoreV1().Secrets(Namespace).Get(ctx, targetSecret, metav1.GetOptions{})
	if err != nil {
		return err
	}
	var s Settings
	if err := json.Unmarshal(sec.Data[settingsKey], &s); err != nil {
		return err
	}
	s.Apps = apps
	if sec.Data[settingsKey], err = json.Marshal(s); err != nil {
		return err
	}
	if _, err := c.CoreV1().Secrets(Namespace).Update(ctx, sec, metav1.UpdateOptions{}); err != nil {
		return err
	}
	return bind(ctx, c, apps)
}

// TakeSpec returns what the runner has stored with Spec, and deletes it.
func TakeSpec(ctx context.Context, c kubernetes.Interface, app string) (string, error) {
	s, err := c.CoreV1().Secrets(Namespace).Get(ctx, specSecret, metav1.GetOptions{})
	if err != nil {
		return "", err
	}
	return string(s.Data[app]), c.CoreV1().Secrets(Namespace).Delete(ctx, specSecret, metav1.DeleteOptions{})
}

// Do runs the program in the cluster and hands over what it prints. It goes on
// there if the connection breaks or ctx ends.
func Do(ctx context.Context, c kubernetes.Interface, say func(string), args ...string) error {
	sec, err := c.CoreV1().Secrets(Namespace).Get(ctx, targetSecret, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("the backup is not set up yet: proxkube app-backup setup")
	}
	var s Settings
	if err := json.Unmarshal(sec.Data[settingsKey], &s); err != nil {
		return err
	}
	name := fmt.Sprintf("%s-%d", args[0], time.Now().UnixMilli())
	j := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: Namespace}, Spec: jobSpecFor(s, args...)}
	if _, err := c.BatchV1().Jobs(Namespace).Create(ctx, j, metav1.CreateOptions{}); err != nil {
		return err
	}
	return follow(ctx, c, name, say)
}

const beginLimit = 5 * time.Minute

func follow(ctx context.Context, c kubernetes.Interface, job string, say func(string)) error {
	begun := time.Now()
	last := ""
	for {
		pods, err := c.CoreV1().Pods(Namespace).List(ctx, metav1.ListOptions{LabelSelector: "batch.kubernetes.io/job-name=" + job})
		if err != nil {
			return err
		}
		if len(pods.Items) > 0 {
			p := pods.Items[len(pods.Items)-1]
			if p.Status.Phase != corev1.PodPending {
				last = stream(ctx, c, p.Name, say)
				return ended(ctx, c, job, last)
			}
			last = waitingFor(p)
		}
		if time.Since(begun) > beginLimit {
			return fmt.Errorf("the backup does not start in the cluster: %s", firstOf(last, "no node takes it"))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func waitingFor(p corev1.Pod) string {
	for _, s := range p.Status.ContainerStatuses {
		if s.State.Waiting != nil {
			return strings.TrimSpace(s.State.Waiting.Reason + " " + s.State.Waiting.Message)
		}
	}
	for _, c := range p.Status.Conditions {
		if c.Status == corev1.ConditionFalse && c.Message != "" {
			return c.Message
		}
	}
	return ""
}

// stream hands over the log line by line and returns the last one.
func stream(ctx context.Context, c kubernetes.Interface, pod string, say func(string)) string {
	rc, err := c.CoreV1().Pods(Namespace).GetLogs(pod, &corev1.PodLogOptions{Follow: true}).Stream(ctx)
	if err != nil {
		return err.Error()
	}
	defer rc.Close()
	last := ""
	sc := bufio.NewScanner(rc)
	sc.Buffer(nil, 64<<20) // a list can be one long line
	for sc.Scan() {
		if msg, ok := strings.CutPrefix(sc.Text(), failPrefix); ok {
			last = msg
			continue
		}
		say(sc.Text())
	}
	return last
}

// failPrefix marks the line with the error, which is the last one.
const failPrefix = "@@failed "

// Fail prints an error so that Do finds it.
func Fail(err error) { fmt.Println(failPrefix + strings.ReplaceAll(err.Error(), "\n", "; ")) }

func ended(ctx context.Context, c kubernetes.Interface, job, problem string) error {
	for {
		j, err := c.BatchV1().Jobs(Namespace).Get(ctx, job, metav1.GetOptions{})
		if err != nil {
			return err
		}
		for _, cond := range j.Status.Conditions {
			if cond.Status != corev1.ConditionTrue {
				continue
			}
			switch cond.Type {
			case batchv1.JobComplete:
				return nil
			case batchv1.JobFailed:
				return errors.New(firstOf(problem, cond.Message, "it failed"))
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

type object interface {
	GetName() string
	GetResourceVersion() string
	SetResourceVersion(string)
}

type store[T object] interface {
	Create(context.Context, T, metav1.CreateOptions) (T, error)
	Update(context.Context, T, metav1.UpdateOptions) (T, error)
	Get(context.Context, string, metav1.GetOptions) (T, error)
}

// put creates an object or replaces it.
func put[T object](ctx context.Context, s store[T], o T) error {
	_, err := s.Create(ctx, o, metav1.CreateOptions{})
	if !k8serrors.IsAlreadyExists(err) {
		return err
	}
	old, err := s.Get(ctx, o.GetName(), metav1.GetOptions{})
	if err != nil {
		return err
	}
	o.SetResourceVersion(old.GetResourceVersion())
	_, err = s.Update(ctx, o, metav1.UpdateOptions{})
	return err
}
