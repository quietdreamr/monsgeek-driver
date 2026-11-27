const app = window.go.main.App;
const $ = id => document.getElementById(id);

function showErr(e) {
	$("err").textContent = e.toString();
	$("err").classList.remove("hidden");
	$("apply").disabled = true;
}

async function init() {
	try {
		$("device").textContent = await app.Device();
		for (const m of await app.Modes()) {
			$("mode").add(new Option(m, m));
		}
		const s = await app.GetLED();
		$("mode").value = s.mode;
		$("color").value = s.color;
		$("brightness").value = s.brightness;
		$("speed").value = s.speed;
		$("dazzle").checked = s.dazzle;
		sync();
	} catch (e) {
		showErr(e);
	}
}

function sync() {
	$("brightnessVal").textContent = $("brightness").value;
	$("speedVal").textContent = $("speed").value;
}

for (const id of ["brightness", "speed", "dazzle"]) {
	$(id).addEventListener("input", sync);
}

// Dazzle cycles the colors and ignores the static RGB. Picking a color
// means the user wants dazzle off.
$("color").addEventListener("input", () => {
	if ($("dazzle").checked) {
		$("dazzle").checked = false;
	}
});

$("apply").addEventListener("click", async () => {
	$("status").textContent = "applying…";
	try {
		const s = await app.SetLED(
			$("mode").value,
			+$("brightness").value,
			+$("speed").value,
			$("color").value,
			$("dazzle").checked,
		);
		$("status").textContent = "ok";
		$("color").value = s.color;
	} catch (e) {
		$("status").textContent = "";
		showErr(e);
	}
});

init();
