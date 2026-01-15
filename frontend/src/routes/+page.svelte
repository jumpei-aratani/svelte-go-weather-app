<script lang="ts">
	type WeatherOut = {
		location: { lat: number; lon: number; timezone: string };
		current: {
			time: string;
			tempC: number;
			feelsLikeC: number;
			humidityPct: number;
			windMS: number;
			precipMM: number;
			code: number;
			summary: string;
		};
		daily: Array<{
			date: string;
			code: number;
			summary: string;
			maxC: number;
			minC: number;
			feelsMaxC: number;
			feelsMinC: number;
			precipProbMaxPct: number;
			precipSumMM: number;
			windMaxMS: number;
		}>;
	};

	const API_BASE = "http://localhost:8080";

	let loading = false;
	let error: string | null = null;
	let data: WeatherOut | null = null;

	function getCurrentPosition(): Promise<GeolocationPosition> {
		return new Promise((resolve, reject) => {
			if (!("geolocation" in navigator)) {
				reject(new Error("このブラウザは位置情報に対応していません"));
				return;
			}
			navigator.geolocation.getCurrentPosition(resolve, reject, {
				enableHighAccuracy: false,
				timeout: 10_000,
				maximumAge: 60_000
			});
		});
	}

	async function fetchWeatherByLocation() {
		loading = true;
		error = null;
		data = null;

		try {
			const pos = await getCurrentPosition();
			const lat = pos.coords.latitude;
			const lon = pos.coords.longitude;

			const res = await fetch(`${API_BASE}/api/weather?lat=${encodeURIComponent(lat)}&lon=${encodeURIComponent(lon)}`);
			if (!res.ok) throw new Error(`HTTP ${res.status}`);
			data = await res.json();
		} catch (e) {
			// 位置情報拒否などもここに来る
			error = e instanceof Error ? e.message : String(e);
		} finally {
			loading = false;
		}
	}

	const fmt = (n: number) => (Number.isFinite(n) ? n.toFixed(1) : "-");
</script>

<main>
	<h1>天気予報（現在地）</h1>

	<button on:click={fetchWeatherByLocation} disabled={loading}>
		{loading ? "取得中..." : "現在地で天気を取得"}
	</button>

	{#if error}
		<p class="error">Error: {error}</p>
		<p class="hint">※ ブラウザの位置情報許可をONにしてください。</p>
	{/if}

	{#if data}
		<section class="card">
			<h2>いまの天気</h2>
			<div class="grid">
				<div><span>気温</span><b>{fmt(data.current.tempC)}℃</b></div>
				<div><span>体感</span><b>{fmt(data.current.feelsLikeC)}℃</b></div>
				<div><span>湿度</span><b>{fmt(data.current.humidityPct)}%</b></div>
				<div><span>風</span><b>{fmt(data.current.windMS)} m/s</b></div>
				<div><span>降水</span><b>{fmt(data.current.precipMM)} mm</b></div>
				<div><span>概要</span><b>{data.current.summary}</b></div>
			</div>
			<p class="meta">
				取得時刻: {data.current.time} / TZ: {data.location.timezone} / ({data.location.lat.toFixed(3)}, {data.location.lon.toFixed(3)})
			</p>
		</section>

		<section class="card">
			<h2>7日予報</h2>
			<div class="table">
				<div class="row head">
					<div>日付</div>
					<div>天気</div>
					<div>最高/最低</div>
					<div>降水確率</div>
					<div>降水量</div>
					<div>最大風</div>
				</div>

				{#each data.daily as d}
					<div class="row">
						<div>{d.date}</div>
						<div>{d.summary}</div>
						<div>{fmt(d.maxC)} / {fmt(d.minC)} ℃</div>
						<div>{fmt(d.precipProbMaxPct)} %</div>
						<div>{fmt(d.precipSumMM)} mm</div>
						<div>{fmt(d.windMaxMS)} m/s</div>
					</div>
				{/each}
			</div>
		</section>
	{/if}
</main>

<style>
	main {
		max-width: 920px;
		margin: 0 auto;
		padding: 2rem;
		font-family: system-ui, -apple-system, Segoe UI, Roboto, Helvetica, Arial, sans-serif;
	}
	h1 {
		margin: 0 0 1rem;
		font-size: 1.6rem;
	}
	button {
		padding: 0.7rem 1.1rem;
		border-radius: 12px;
		border: 1px solid #bbb;
		font-weight: 700;
		cursor: pointer;
	}
	button:disabled {
		opacity: 0.6;
		cursor: not-allowed;
	}
	.error {
		margin-top: 1rem;
		color: #b00020;
		font-weight: 700;
	}
	.hint {
		color: #666;
		margin-top: 0.25rem;
	}
	.card {
		margin-top: 1.25rem;
		padding: 1.25rem;
		border: 1px solid #e1e1e1;
		border-radius: 16px;
	}
	.grid {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		gap: 0.75rem;
		margin-top: 0.75rem;
	}
	.grid div {
		border: 1px solid #eee;
		border-radius: 12px;
		padding: 0.75rem;
	}
	.grid span {
		display: block;
		color: #666;
		font-size: 0.9rem;
	}
	.grid b {
		font-size: 1.1rem;
	}
	.meta {
		margin-top: 0.75rem;
		color: #666;
		font-size: 0.95rem;
	}
	.table {
		margin-top: 0.75rem;
		border: 1px solid #eee;
		border-radius: 12px;
		overflow: hidden;
	}
	.row {
		display: grid;
		grid-template-columns: 1.2fr 1fr 1fr 0.8fr 0.8fr 0.8fr;
		gap: 0.5rem;
		padding: 0.65rem 0.75rem;
		border-top: 1px solid #eee;
		align-items: center;
	}
	.row.head {
		border-top: none;
		background: #fafafa;
		font-weight: 700;
	}
</style>
