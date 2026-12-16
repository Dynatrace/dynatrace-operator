# Removes ":istio: ${{ env.<X>_ISTIO }}" from the Slack payload when env <X>_ISTIO is empty (no Istio on the cluster),
# so the environment cell shows just the environment name. Slack templating can't drop elements itself.
def istio_var: [(.text? // "") | capture("^\\s*\\$\\{\\{ env\\.(?<v>[A-Z0-9_]+_ISTIO) \\}\\}$").v] | first;
def empty_istio: type == "object" and .type == "text" and (istio_var as $v | $v != null and (env[$v] // "") == "");
def istio_emoji: . == {"type": "emoji", "name": "istio"};
walk(
  if type == "array" then
    . as $a
    | [range(length) | select(
        ($a[.] | empty_istio | not)
        and (($a[.] | istio_emoji) and . + 1 < ($a | length) and ($a[. + 1] | empty_istio) | not)
      ) | $a[.]]
  else . end
)
