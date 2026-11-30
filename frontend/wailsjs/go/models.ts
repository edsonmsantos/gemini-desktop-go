export namespace main {
	
	export class AppConfigResponse {
	    port: number;
	    baseUrl: string;
	    agent: string;
	    token: string;
	    developerMode: boolean;
	    updateChannel: string;
	
	    static createFrom(source: any = {}) {
	        return new AppConfigResponse(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.port = source["port"];
	        this.baseUrl = source["baseUrl"];
	        this.agent = source["agent"];
	        this.token = source["token"];
	        this.developerMode = source["developerMode"];
	        this.updateChannel = source["updateChannel"];
	    }
	}

}

export namespace updater {
	
	export class UpdateInfo {
	    version: string;
	    url: string;
	    sha256: string;
	    size: number;
	    notes: string;
	    releasedAt: string;
	
	    static createFrom(source: any = {}) {
	        return new UpdateInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.url = source["url"];
	        this.sha256 = source["sha256"];
	        this.size = source["size"];
	        this.notes = source["notes"];
	        this.releasedAt = source["releasedAt"];
	    }
	}

}

