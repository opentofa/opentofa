// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

// patentGrant marks a text that adds rights on patents to a licence.
const patentGrant = "patent grant"

// accepted has the fingerprints of the texts that were read and whose terms
// allow this project, under the MIT licence, to be distributed with them. The
// values are SPDX identifiers.
var accepted = map[string]string{
	"c2ba11eed5cffd5b24ebc2ff9c1f5eb373729f6c9237dd392bff21ddc11b358c": "BSD-1-Clause", // fiat-crypto, in the Go standard library
	"25dbcdf22643709f878499d18098915e95142b5ab825ed968d1ec927ae769ca3": "BSD-1-Clause", // fiat-crypto, in the Go standard library
	"c1b468e60942d8bc6652581fbeebfbc40fab6e7d10833a6de70ab4c26bb3f2b2": "BSD-2-Clause", // the ELF constants of FreeBSD, in the Go standard library
	"e84a8571d06394a04e77cda312503b545d954405b85eb81b81ea553768f8a51d": "BSD-2-Clause",
	"f8bfe54a6f29d648c1f25c88f80abb1f53f524a1a644b2c026f083816fada6c0": "BSD-2-Clause",             // keywrap, in ProtonMail/go-crypto
	"007b3d40ce7cedf5f8887eef1ae4a005bef75429f4beb711d26cf5f2307f3299": "BSD-3-Clause",             // names the age project
	"3fcde0ae9a71ed49af7f4c63a141fb0cc1bcd2b556fc004f52636e291aee2ed5": "BSD-3-Clause",             // names Google Inc., with the header of Protocol Buffers
	"64dbc3aba3182a59f5636cc09ad15660b5b5aca6d6f57de1cea2a67386f270e8": "BSD-3-Clause",             // names Google LLC
	"98fbd586372c22ed6ebb52f48c8a97ed944f908f521f7fb5c2fa6866b8983d41": "BSD-3-Clause",             // names Google Inc.
	"e67a28b98bc45809b4963df778c62512492386503bfb2d148039abcf2d3525a7": "BSD-3-Clause",             // names the copyright holder
	"f8a0c0cc5b1956d78ee8355f2a1c092e01b14991bdaa0d5aee4e18a0f7dcbfa8": "BSD-3-Clause",             // names Cloudflare, then Google Inc. for the code of Go
	"1673fc9bcd589fe70a9a86f9052219695248c51a4ca3aac699ce94492880d439": "MIT",                      // titled The MIT License (MIT)
	"56959050891f7b737ac4e803051170c7197f02df73d80bd9a78d968e305bf558": "MIT",                      // without a title
	"69539425723b87be2bdbc194c23a63b78c57c7a0ea2b261b3845c396bc7bda60": "MIT",                      // titled MIT License
	"8ee6fc368daa92fa82e878c13df15a7a5d5cc5d691897e46b0d9fa0074799b56": "MIT",                      // titled MIT License (Expat)
	"39493711cffc89f32d1b717e8eb5c09c8a1eebbb57471112457dc5cc1be7d204": "MIT AND Unicode-DFS-2016", // go-textseg; its Apache-2.0 part is for programs that are not compiled
	"5b0cc88e22a82040428fa64c42868c1cadfcba123b56128368d55e85b5b5b16f": "Apache-2.0",               // without its appendix
	"948703bcf1cb4a2dafd21676dd01e40a58fe21bd9b425c000b9070eccb441092": "Apache-2.0",
	"7929ea23aaecb75765cde47de544fa4507cbb17d4b67c8847d446e918b66bf3d": "MPL-2.0", // with curly quotes
	"d24725669427fbb82a1170efc2d323fbc2556c3dd9b3e5beda44a7a4b4002bd1": "MPL-2.0", // with straight quotes
	"78d44ee722d3a544ef5df280b6500156f2a569d89c62de1f7156a2b05c8bd149": "Unicode-3.0",
	"0975ea6763fe96914f142e05700124a1507b7ccea845897277eedd388d6cf4a5": "SunPro",            // FreeBSD msun, in the Go standard library
	"8af7338c333bf3fd3ab68a6473c59317f314e38b3d406d1ed83dfc090a508db8": "SunPro",            // FreeBSD msun, in the Go standard library
	"df26651053157fbecb2e525989933af2c38abb751fcf9dde91b314e711add7dd": "SunPro",            // FreeBSD msun, in the Go standard library
	"fd242d720be4b9d1fef1adc5d10aefeb2784b1b645c0461021353b003adb6a85": "LicenseRef-Cephes", // free use without support, in the Go standard library
	"3c84b737edff98e8213d28fcf7dd8938884fe1f1c6927d8d06a08ad3987161f3": patentGrant,         // Google, for the code of Go
}

var (
	holder = regexp.MustCompile(`(?i)^\W*(portions |revisions )?copyright .*(\(c\)|©|[0-9]{4}|authors|inc\.)`)
	// said is in a line that has terms and not only a holder.
	said = regexp.MustCompile(`(?i)\b(notice|licen[cs]\w*|permi\w+|used?|distribut\w*|must|may|not|holders?|provided)\b`)
)

// fingerprint identifies the terms of a licence, whatever its lines, its case
// and who holds the copyright.
func fingerprint(content string) string {
	var words []string
	for line := range strings.Lines(content) {
		if holder.MatchString(line) && !said.MatchString(line) {
			continue
		}
		words = append(words, strings.Fields(strings.ToLower(line))...)
	}
	sum := sha256.Sum256([]byte(strings.Join(words, " ")))
	return hex.EncodeToString(sum[:])
}
