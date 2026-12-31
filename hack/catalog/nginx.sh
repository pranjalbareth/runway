# Writes a page with TITLE and TEXT that shows the addresses in SHOW, and sends
# the paths in ROUTES to the other services.
cat > /usr/share/nginx/html/index.html <<HTML
<!doctype html><meta charset=utf-8><meta name=viewport content="width=device-width"><title>$TITLE</title>
<style>body{background:#0b0d0a;color:#e8eee0;font:16px/1.5 system-ui;max-width:44rem;margin:3rem auto;padding:0 1rem}
h1{font-size:2.6rem;color:#c6ff3d}pre{background:#161a13;padding:1rem;border-radius:.5rem;white-space:pre-wrap}a{color:#c6ff3d}</style>
<h1>$TITLE</h1><p>$TEXT</p>
<div id=out></div><script>
for (const path of "$SHOW".split(" ").filter(Boolean)) {
  const box = document.createElement("pre"); out.append(box)
  const load = () => fetch(path).then(r => r.json()).then(d => { box.textContent = path + "\n" + JSON.stringify(d, null, 2) })
    .catch(e => { box.textContent = path + "\nnot yet: " + e.message })
  load(); setInterval(load, 3000)
}
</script>
HTML
# Names are looked up on each request, so it starts before the others do.
dns=$(awk '/^nameserver/{print $2; exit}' /etc/resolv.conf)
domain=$(awk '/^search/{print $2; exit}' /etc/resolv.conf)
{
  echo "server { listen 8080; root /usr/share/nginx/html; resolver $dns valid=5s;"
  for r in $ROUTES; do
    echo "location ${r%%=*}/ { set \$to ${r#*=}.$domain:${PORT:-8080}; rewrite ^${r%%=*}/(.*)\$ /\$1 break; proxy_pass http://\$to; }"
  done
  echo "}"
} > /etc/nginx/conf.d/default.conf
sed -i 's/^worker_processes.*/worker_processes 1;/' /etc/nginx/nginx.conf
exec nginx -g 'daemon off;'
