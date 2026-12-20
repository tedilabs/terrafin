#!/bin/sh
# Give the demo its own projects, credentials boundary, history and daemon.
set -eu
umask 077
bin="$(pwd -P)/bin/terrafin"
if [ ! -t 0 ] || [ ! -t 1 ]; then
    echo "Run make demo in an interactive terminal." >&2
    exit 1
fi
if [ -z "${DEMO:-}" ]; then
    demo=$(mktemp -d /tmp/terrafin-demo.XXXXXXXX)
    mkdir -p "$demo/home" "$demo/shared/labels"
    echo 'output "environment" { value = terraform.workspace }' >"$demo/shared/labels/main.tf"
    for service in api gateway workers; do
        dir="$demo/harbor/$service"
        for workspace in dev prod stage; do
            mkdir -p "$dir/terraform.tfstate.d/$workspace"
        done
        cp examples/demo/main.tf "$dir/main.tf"
        echo 'module "labels" { source = "../../shared/labels" }' >"$dir/modules.tf"
        printf 'service = "%s"\n' "$service" >"$dir/terraform.tfvars"
        echo 'zones = ["west"]' >"$dir/dev.tfvars"
        echo 'zones = ["east", "west"]' >"$dir/stage.tfvars"
        echo 'zones = ["east", "west", "central"]' >"$dir/prod.tfvars"
    done
else
    demo="$DEMO"
    if [ ! -d "$demo/home" ] || [ ! -d "$demo/harbor/api" ]; then
        echo "No demo found at $demo. Use make demo for a fresh sandbox." >&2
        exit 1
    fi
fi
cd "$demo/harbor"
demo_exec() {
    env -i HOME="$demo/home" PATH="$PATH" LANG="${LANG:-en_US.UTF-8}" \
        TERM="${TERM:-xterm-256color}" COLORTERM="${COLORTERM:-}" NO_COLOR="${NO_COLOR:-}" \
        CHECKPOINT_DISABLE=1 GIT_CEILING_DIRECTORIES="$demo" "$@"
}
if ! demo_exec terraform version -json >/dev/null; then
    echo "Put the Terraform CLI on PATH for an isolated home." >&2
    exit 1
fi
trap 'printf "\nResume this demo with make demo DEMO=%s\n" "$demo"' EXIT
if [ -z "${DEMO:-}" ]; then
    # Seed only the fresh, private copy of the built-in terraform_data project.
    # Reopening an existing sandbox must preserve the user's changes.
    echo "Preparing local demo state for api/dev, api/stage and api/prod…"
    demo_exec env TF_DATA_DIR="$demo/setup" terraform -chdir=api init -input=false >/dev/null
    seed_api() {
        workspace=$1
        shift
        demo_exec env TF_DATA_DIR="$demo/setup" TF_WORKSPACE="$workspace" \
            terraform -chdir=api apply -input=false -auto-approve "$@" >/dev/null
    }
    seed_api dev -var-file=dev.tfvars -var=service=api-v1
    seed_api stage
    seed_api prod -var-file=stage.tfvars
fi
demo_exec "$bin" --all
