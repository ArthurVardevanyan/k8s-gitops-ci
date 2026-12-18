package batch

import (
	runtime "github.com/ArthurVardevanyan/k8s-gitops-ci/pkg/validator/runtime"
)

// batchValidationPath is pkg/apis/batch/validation/validation.go in
// kubernetes/kubernetes, which holds every rule ported by this package.
const batchValidationPath = "pkg/apis/batch/validation/validation.go"

// validatedAt is the kubernetes/kubernetes tag every digest below was taken
// at. It matches the tag derived from go.mod that
// `task verify:upstream-refs` pins to.
const validatedAt = "v1.38.0"

// upstreamRefs cites the exact upstream Kubernetes function each check in this
// package ports. See pkg/validator/runtime/upstream.go for why a file-only
// citation is not accepted, and docs/CI.md for the standard.
var upstreamRefs = map[string]runtime.UpstreamRef{
	// --- Job ---------------------------------------------------------------
	"kubernetes/batch/parallelism-invalid": {
		Path:        batchValidationPath,
		Functions:   []string{"validateJobSpec"},
		Digest:      "sha256:df68f696a121ea669c014fd8517f7ee6713af7a160ce0ad6c7b680564fd4026d",
		ValidatedAt: validatedAt,
		Note: "Ports the ValidateNonnegativeField(*spec.Parallelism, ...) branch. The indexed-completion " +
			"upper-bound branches on the same field are not ported: they are cross-field rules against " +
			"spec.completionMode and spec.completions.",
	},
	"kubernetes/batch/backoff-limit-invalid": {
		Path:        batchValidationPath,
		Functions:   []string{"validateJobSpec"},
		Digest:      "sha256:df68f696a121ea669c014fd8517f7ee6713af7a160ce0ad6c7b680564fd4026d",
		ValidatedAt: validatedAt,
		Note:        "Ports the ValidateNonnegativeField(*spec.BackoffLimit, ...) branch. An unset backoffLimit is skipped, matching the upstream nil guard (defaulting supplies 6).",
	},

	// --- CronJob -----------------------------------------------------------
	"kubernetes/batch/schedule-invalid": {
		Path:        batchValidationPath,
		Functions:   []string{"validateCronJobSpec", "validateScheduleFormat"},
		Digest:      "sha256:516e72e496d386fe4f8257dcd5f07be197ca3b6d4fd24741bab05b6d4717c009",
		ValidatedAt: validatedAt,
		Note: "Ports the ParseCronScheduleWithPanicRecovery -> field.Invalid branch, calling the " +
			"same parser upstream does: cron.ParseStandard from github.com/robfig/cron/v3 at the " +
			"v3.0.1 revision Kubernetes pins, wrapped in the same panic recovery (ParseStandard " +
			"panics on inputs such as \"TZ=0\"). Also ports the schedule Required branch, but only " +
			"when the key is present and empty: until v1.38.0 that was validateCronJobSpec's " +
			"len(spec.Schedule) == 0 -> field.Required branch, which upstream then moved to the " +
			"declarative +k8s:required marker on CronJobSpec.Schedule, enforced by the generated " +
			"Validate_CronJobSpec cited below. An omitted schedule is left to the schema's " +
			"`required` array to avoid double-reporting; that array does not cover an " +
			"explicitly-empty schedule, since it asserts the key exists and the schema puts no " +
			"minLength on the value. The TZ-vs-timeZone conflict branches are not ported, since " +
			"they depend on the CronJobTimeZone feature gate.",
		Additional: []runtime.UpstreamRef{{
			Path:        "pkg/apis/batch/v1/zz_generated.validations.go",
			Functions:   []string{"Validate_CronJobSpec"},
			Digest:      "sha256:c765d53193038dbf1d3328177ea7d85f334847d3067ed756eeabec94a593c344",
			ValidatedAt: validatedAt,
			Note: "Enforces the Required half of this rule since v1.38.0: validate.RequiredValue " +
				"on the schedule field (rejects the empty string), generated from the " +
				"+k8s:required marker. The marker itself is a comment in " +
				"staging/src/k8s.io/api/batch/v1/types.go, which the digest mechanism strips, " +
				"so this generated function is the closest citable form of it - the same " +
				"reasoning behind the SetObjectDefaults_Pod citation for the " +
				"ContainerPort.Protocol +default=\"TCP\" marker.",
		}},
	},
	"kubernetes/batch/concurrency-policy-invalid": {
		Path:        batchValidationPath,
		Functions:   []string{"validateConcurrencyPolicy"},
		Digest:      "sha256:f2c4f05dd911b613d8067e95521871efb0eb340a977088979d9e477623d9e289",
		ValidatedAt: validatedAt,
		Note:        "Ports the default -> field.NotSupported branch. Deliberate divergence: the empty case, which upstream reports Required, is skipped because defaulting supplies Allow.",
	},
	"kubernetes/batch/failed-jobs-history-limit-invalid": {
		Path:        batchValidationPath,
		Functions:   []string{"validateCronJobSpec"},
		Digest:      "sha256:3b82534dee3e38f1b43c13259d8b16929548a537c1e11984d9881a7ef832616f",
		ValidatedAt: validatedAt,
		Note:        "Ports the ValidateNonnegativeField(*spec.FailedJobsHistoryLimit, ...) branch; zero is valid, matching upstream.",
	},
	"kubernetes/batch/successful-jobs-history-limit-invalid": {
		Path:        batchValidationPath,
		Functions:   []string{"validateCronJobSpec"},
		Digest:      "sha256:3b82534dee3e38f1b43c13259d8b16929548a537c1e11984d9881a7ef832616f",
		ValidatedAt: validatedAt,
		Note:        "Ports the ValidateNonnegativeField(*spec.SuccessfulJobsHistoryLimit, ...) branch; zero is valid, matching upstream.",
	},
	"kubernetes/batch/starting-deadline-seconds-invalid": {
		Path:        batchValidationPath,
		Functions:   []string{"validateCronJobSpec"},
		Digest:      "sha256:3b82534dee3e38f1b43c13259d8b16929548a537c1e11984d9881a7ef832616f",
		ValidatedAt: validatedAt,
		Note:        "Ports the ValidateNonnegativeField(*spec.StartingDeadlineSeconds, ...) branch.",
	},
}
