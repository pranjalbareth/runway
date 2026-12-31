#!/usr/bin/env python3
"""Repair the generated Helm chart.

kubebuilder's helm/v2-alpha plugin assumes a project has exactly one
ServiceAccount and one image. Runway has two of each (controller and portal),
so the plugin drops the controller's ServiceAccount, templates the portal's
as if it were the controller's, and leaves the portal image hard-coded,
without the pull policy.
It also drops the controller's Role in its own namespace, because that has the
same name as its ClusterRole. `make helm-chart` runs this right after the
plugin to put those four right.
"""
import pathlib
import sys

chart = pathlib.Path(__file__).resolve().parent.parent / "dist" / "chart" / "templates"

(chart / "rbac" / "controller-manager-sa.yaml").write_text("""{{- if .Values.serviceAccount.enabled }}
apiVersion: v1
kind: ServiceAccount
metadata:
  {{- with .Values.serviceAccount.annotations }}
  annotations:
    {{- toYaml . | nindent 4 }}
  {{- end }}
  {{- with .Values.serviceAccount.labels }}
  labels:
    {{- toYaml . | nindent 4 }}
  {{- end }}
  name: {{ include "runway.serviceAccountName" . }}
  namespace: {{ .Release.Namespace }}
{{- end }}
""")

(chart / "rbac" / "portal.yaml").write_text("""apiVersion: v1
kind: ServiceAccount
metadata:
  name: {{ include "runway.resourceName" (dict "suffix" "portal" "context" $) }}
  namespace: {{ .Release.Namespace }}
""")

portal = chart / "extras" / "portal-server.yaml"
text = portal.read_text()
image = ('image: "{{ .Values.manager.image.repository | default "controller" }}'
         '{{- if not (contains "@" (.Values.manager.image.repository | default "controller")) }}'
         ':{{ .Values.manager.image.tag | default .Chart.AppVersion }}{{- end }}"')
if "image: controller:latest" not in text and image not in text:
    sys.exit("helm-fixup: portal image line not found; the plugin's output changed")
text = text.replace("image: controller:latest", image)
# Without this, a "latest" tag is always pulled, even when the node has the image.
pull = """        {{- with .Values.manager.image.pullPolicy }}
        imagePullPolicy: {{ . }}
        {{- end }}
"""
if pull not in text:
    text = text.replace(image + "\n", image + "\n" + pull)
sa = 'serviceAccountName: {{ include "runway.resourceName" (dict "suffix" "portal" "context" $) }}'
text = text.replace("serviceAccountName: runway-portal", sa)
if sa not in text:
    sys.exit("helm-fixup: portal serviceAccountName line not found; the plugin's output changed")
portal.write_text(text)
# Copied from the plain installer, so the chart cannot grant anything else.
installer = (chart.parent.parent / "install.yaml").read_text().split("\n---\n")
documents = [d for d in installer if "\nkind: Role" in d and "name: runway-manager-role" in d and "ClusterRole" not in d]
if len(documents) != 2:
    sys.exit("helm-fixup: expected the controller's Role and RoleBinding in dist/install.yaml")
text = "\n---\n".join(d.strip() for d in documents) + "\n"
text = text.replace("name: runway-controller-manager", 'name: {{ include "runway.serviceAccountName" . }}')
for suffix in ("manager-rolebinding", "manager-role"):
    text = text.replace(f"name: runway-{suffix}\n", 'name: {{ include "runway.resourceName" (dict "suffix" "%s" "context" $) }}\n' % suffix)
text = text.replace("namespace: runway-system", "namespace: {{ .Release.Namespace }}")
(chart / "rbac" / "manager-namespace-role.yaml").write_text(text)

print("helm-fixup: chart repaired")
