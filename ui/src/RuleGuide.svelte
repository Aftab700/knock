<script>
  export let zone;
  export let onBack;

  const httpExample = `kind == "request" &&
req.Method == "POST" &&
(req.Path startsWith "/api/" || req.Path startsWith "/upload/") &&
len(req.Headers["Content-Type"]) > 0 &&
req.Headers["Content-Type"][0] contains "application/json" &&
(req.Body contains "\\"token\\"" || req.Body contains "\\"password\\"")`;

  const dnsExample = `kind == "query" &&
(dns.Type == "A" || dns.Type == "AAAA" || dns.Type == "TXT") &&
(host == "oast.example.test" || host endsWith ".oast.example.test")`;

  const smtpExample = `kind == "message" &&
len(smtp.To) > 0 &&
smtp.From matches "(?i)@trusted\\\\.example$" &&
all(smtp.To, {# endsWith "@example.test"}) &&
len(smtp.Headers["Subject"]) > 0 &&
smtp.Headers["Subject"][0] matches "(?i)(invoice|payment|password)"`;

  const authExample = `kind == "auth" && smtp.Username != "" &&
(smtp.Username contains "@example.test" || smtp.Password matches ".{12,}")`;
</script>

<section class="rule-guide">
  <header class="page-heading">
    <div>
      <p class="eyebrow">Rule documentation · {zone?.name || 'Selected zone'}</p>
      <h1>Rule guide</h1>
      <p>Build protocol-specific expressions to find interactions and choose custom replies.</p>
    </div>
    <button type="button" on:click={onBack}>Back to rules</button>
  </header>

  <div class="rule-guide-layout">
    <nav class="rule-guide-toc" aria-label="Guide sections">
      <strong>On this page</strong>
      <a href="#start">How rules work</a>
      <a href="#workflow">Create and validate</a>
      <a href="#common-context">Common variables</a>
      <a href="#http-fields">HTTP fields</a>
      <a href="#dns-fields">DNS fields</a>
      <a href="#smtp-fields">SMTP fields</a>
      <a href="#syntax">Expression syntax</a>
      <a href="#examples">Complex examples</a>
      <a href="#functions">Functions</a>
      <a href="#responses">Responses</a>
      <a href="#troubleshooting">Troubleshooting</a>
    </nav>

    <article class="rule-guide-content">
      <section class="guide-section" id="start">
        <p class="eyebrow">Overview</p>
        <h2>How rules work</h2>
        <p>A rule has a protocol, a Boolean expression, and an optional response. Knock evaluates enabled rules for the selected zone and protocol whenever it records an interaction. The expression must compile and return either <code>true</code> or <code>false</code>.</p>
        <p>Every matching rule is recorded with the interaction. When more than one matching rule has a custom response that applies to that event, the first applicable response in rule order is sent. Rules without a custom response only record the match.</p>
        <div class="guide-callout"><strong>Protocol fields are isolated.</strong> An HTTP rule can use <code>req.*</code>, a DNS rule can use <code>dns.*</code>, and an SMTP rule can use <code>smtp.*</code>. All three can use the common variables below. A field from another protocol will fail validation.</div>
      </section>

      <section class="guide-section" id="workflow">
        <p class="eyebrow">First rule</p>
        <h2>Create and validate a rule</h2>
        <ol>
          <li>Open <strong>Rules</strong> in a zone where you can manage rules, then choose <strong>New rule</strong>.</li>
          <li>Enter a name and select HTTP, DNS, or SMTP. The selected protocol determines which fields the editor suggests.</li>
          <li>Write an expression. Use the autocomplete menu to discover fields, enum values, functions, and operators. Press <kbd>Ctrl-Space</kbd> to open suggestions, <kbd>↑</kbd>/<kbd>↓</kbd> to move, and <kbd>Enter</kbd> to accept.</li>
          <li>Choose <strong>Validate</strong>. This checks the expression and response configuration without saving the rule.</li>
          <li>Optionally configure a custom response, then choose <strong>Save rule</strong>.</li>
        </ol>
        <p>A simple HTTP rule that matches requests to a probe path is:</p>
        <pre><code>req.Path startsWith "/probe"</code></pre>
      </section>

      <section class="guide-section" id="common-context">
        <h2>Common variables</h2>
        <p>These variables are available to every protocol-specific rule. Names are lowercase and case-sensitive.</p>
        <div class="guide-table-wrap">
          <table>
            <thead><tr><th>Variable</th><th>Type</th><th>Meaning</th></tr></thead>
            <tbody>
              <tr><td><code>protocol</code></td><td>string</td><td><code>http</code>, <code>dns</code>, or <code>smtp</code>.</td></tr>
              <tr><td><code>kind</code></td><td>string</td><td>Event category. HTTP: <code>request</code>; DNS: <code>query</code>, <code>invalid</code>; SMTP: <code>message</code>, <code>command</code>, <code>auth</code>, <code>auth_step</code>.</td></tr>
              <tr><td><code>zone</code></td><td>string</td><td>Zone associated with the captured event. It can be empty on events that cannot be associated with a zone.</td></tr>
              <tr><td><code>host</code></td><td>string</td><td>Host or queried name recorded with the event. Its exact source depends on the listener and event kind.</td></tr>
            </tbody>
          </table>
        </div>
        <p>Use <code>kind</code> when an expression should apply only to one event category. For example, <code>kind == "message"</code> keeps an SMTP rule from matching SMTP command or authentication events.</p>
      </section>

      <section class="guide-section" id="http-fields">
        <h2>HTTP fields: <code>req.*</code></h2>
        <p>HTTP events have kind <code>request</code>. Request bodies are stored as text and are capped at 64 KiB; inspect <code>req.Truncated</code> when the distinction matters.</p>
        <div class="guide-table-wrap">
          <table>
            <thead><tr><th>Field</th><th>Type</th><th>Meaning</th></tr></thead>
            <tbody>
              <tr><td><code>req.Method</code></td><td>string</td><td>HTTP method. Common suggestions include GET, POST, PUT, DELETE, PATCH, HEAD, and OPTIONS.</td></tr>
              <tr><td><code>req.Path</code></td><td>string</td><td>Request URI, including its query string.</td></tr>
              <tr><td><code>req.Host</code></td><td>string</td><td>Host associated with the captured zone.</td></tr>
              <tr><td><code>req.HostHeader</code></td><td>string</td><td>Host value from the incoming HTTP request.</td></tr>
              <tr><td><code>req.Proto</code></td><td>string</td><td>HTTP protocol version, such as <code>HTTP/1.1</code>.</td></tr>
              <tr><td><code>req.Headers</code></td><td>map of string to string list</td><td>Parsed request headers. Index the map by header name, then index the value list.</td></tr>
              <tr><td><code>req.Trailers</code></td><td>map of string to string list</td><td>Parsed request trailers.</td></tr>
              <tr><td><code>req.RawRequestLine</code></td><td>byte list</td><td>Captured raw request line.</td></tr>
              <tr><td><code>req.RawHeaders</code></td><td>byte list</td><td>Raw header bytes when malformed or incomplete headers are captured.</td></tr>
              <tr><td><code>req.RawTrailers</code></td><td>byte list</td><td>Raw trailer bytes when malformed or incomplete trailers are captured.</td></tr>
              <tr><td><code>req.Malformed</code></td><td>Boolean</td><td>Whether malformed HTTP metadata was detected.</td></tr>
              <tr><td><code>req.HeadersTruncated</code>, <code>req.TrailersTruncated</code></td><td>Boolean</td><td>Whether the corresponding raw metadata was truncated.</td></tr>
              <tr><td><code>req.Body</code></td><td>string</td><td>Captured request body, up to 64 KiB.</td></tr>
              <tr><td><code>req.BodyError</code></td><td>string</td><td>Body read error, or an empty string when there was no read error.</td></tr>
              <tr><td><code>req.Truncated</code></td><td>Boolean</td><td>Whether the request body exceeded the capture limit.</td></tr>
              <tr><td><code>req.Remote</code></td><td>string</td><td>Remote address recorded for the request.</td></tr>
            </tbody>
          </table>
        </div>
        <p>For headers, guard list indexing when the header is optional. For example, <code>len(req.Headers["Authorization"]) &gt; 0 &amp;&amp; req.Headers["Authorization"][0] startsWith "Bearer "</code>.</p>
      </section>

      <section class="guide-section" id="dns-fields">
        <h2>DNS fields: <code>dns.*</code></h2>
        <p>DNS events have kind <code>query</code> for parsed requests or <code>invalid</code> for malformed packets. Query type names are strings; uncommon types may appear as <code>TYPE####</code>.</p>
        <div class="guide-table-wrap">
          <table>
            <thead><tr><th>Field</th><th>Type</th><th>Meaning</th></tr></thead>
            <tbody>
              <tr><td><code>dns.Name</code></td><td>string</td><td>Queried name, also available as <code>host</code>.</td></tr>
              <tr><td><code>dns.Type</code></td><td>string</td><td>Query type, such as <code>A</code>, <code>AAAA</code>, <code>TXT</code>, or an uncommon <code>TYPE####</code>.</td></tr>
              <tr><td><code>dns.Class</code></td><td>string</td><td>Query class, commonly <code>IN</code>.</td></tr>
              <tr><td><code>dns.Raw</code></td><td>byte list</td><td>Raw packet bytes for malformed packets.</td></tr>
              <tr><td><code>dns.ParseError</code></td><td>string</td><td>Parse failure details for an invalid packet.</td></tr>
              <tr><td><code>dns.QuestionCount</code>, <code>dns.Opcode</code></td><td>integer</td><td>Question count and DNS opcode when available.</td></tr>
              <tr><td><code>dns.Remote</code></td><td>string</td><td>Remote address recorded for the query.</td></tr>
            </tbody>
          </table>
        </div>
        <p>Malformed packet fields can be empty or zero when the packet did not contain enough data to parse them. Check <code>kind</code> before applying logic that is specific to invalid packets.</p>
      </section>

      <section class="guide-section" id="smtp-fields">
        <h2>SMTP fields: <code>smtp.*</code></h2>
        <p>SMTP events include commands, captured messages, and authentication events. Fields unrelated to an event kind are empty, false, or zero. Message payloads are capped at 64 KiB.</p>
        <div class="guide-table-wrap">
          <table>
            <thead><tr><th>Field</th><th>Type</th><th>Meaning</th></tr></thead>
            <tbody>
              <tr><td><code>smtp.Command</code>, <code>smtp.Argument</code></td><td>string</td><td>Command name and argument for command events.</td></tr>
              <tr><td><code>smtp.From</code></td><td>string</td><td>Envelope sender for captured messages.</td></tr>
              <tr><td><code>smtp.To</code></td><td>string list</td><td>Envelope recipients for captured messages.</td></tr>
              <tr><td><code>smtp.MailCommand</code>, <code>smtp.RcptCommands</code>, <code>smtp.DataCommand</code></td><td>string / string list</td><td>Captured raw envelope commands.</td></tr>
              <tr><td><code>smtp.Port</code></td><td>integer</td><td>Listener port that accepted the connection.</td></tr>
              <tr><td><code>smtp.Headers</code></td><td>map of string to string list</td><td>Parsed message headers.</td></tr>
              <tr><td><code>smtp.Raw</code></td><td>byte list</td><td>Captured raw message payload.</td></tr>
              <tr><td><code>smtp.HeaderError</code>, <code>smtp.ReadError</code></td><td>string</td><td>Header parsing and message read errors.</td></tr>
              <tr><td><code>smtp.Truncated</code>, <code>smtp.EnvelopeTruncated</code>, <code>smtp.RecipientTruncated</code></td><td>Boolean</td><td>Whether message, envelope, or recipient capture was truncated.</td></tr>
              <tr><td><code>smtp.RecipientCount</code></td><td>integer</td><td>Total recipient count observed.</td></tr>
              <tr><td><code>smtp.Username</code>, <code>smtp.Password</code></td><td>string</td><td>Credentials captured by an AUTH event.</td></tr>
              <tr><td><code>smtp.Token</code></td><td>string</td><td>Raw authentication token captured for AUTH or an authentication step.</td></tr>
              <tr><td><code>smtp.Remote</code></td><td>string</td><td>Remote address recorded for the SMTP connection.</td></tr>
            </tbody>
          </table>
        </div>
      </section>

      <section class="guide-section" id="syntax">
        <h2>Expression syntax</h2>
        <div class="guide-table-wrap">
          <table>
            <thead><tr><th>Purpose</th><th>Operators and examples</th></tr></thead>
            <tbody>
              <tr><td>Compare</td><td><code>==</code>, <code>!=</code>, <code>&lt;</code>, <code>&lt;=</code>, <code>&gt;</code>, <code>&gt;=</code>. Example: <code>smtp.Port == 2525</code>.</td></tr>
              <tr><td>Combine conditions</td><td><code>&amp;&amp;</code> / <code>and</code>, <code>||</code> / <code>or</code>, and unary <code>!</code> / <code>not</code>. Parentheses control grouping.</td></tr>
              <tr><td>Match strings</td><td><code>contains</code>, <code>startsWith</code>, <code>endsWith</code>, and <code>matches</code>. Example: <code>dns.Name endsWith ".example.test"</code>.</td></tr>
              <tr><td>Negate a string or membership test</td><td><code>not contains</code>, <code>not matches</code>, <code>not startsWith</code>, <code>not endsWith</code>, and <code>not in</code>.</td></tr>
              <tr><td>Check membership</td><td><code>in</code> checks an item against an array or map. Example: <code>"a@example.test" in smtp.To</code>.</td></tr>
              <tr><td>Arithmetic</td><td><code>+</code>, <code>-</code>, <code>*</code>, <code>/</code>, and <code>%</code> can be used inside a Boolean comparison.</td></tr>
              <tr><td>Index values</td><td>Use <code>["Header-Name"]</code> to look up a map entry and <code>[0]</code> for the first value in a list. Check <code>len(...)</code> before indexing optional values.</td></tr>
            </tbody>
          </table>
        </div>
        <p>String literals can use single or double quotes. Field names and variable names are case-sensitive. A map lookup can return an empty list when the key is absent.</p>
        <p><code>matches</code> uses Go regular expressions. Patterns are unanchored unless you add anchors: <code>"^/admin(/|$)"</code> matches an admin path from its beginning.</p>
      </section>

      <section class="guide-section" id="examples">
        <p class="eyebrow">Patterns</p>
        <h2>Complex rule examples</h2>
        <h3>HTTP: POST JSON to a sensitive endpoint</h3>
        <p>This combines method and path checks, guards an optional header before indexing it, then looks for a proof-bearing body value.</p>
        <pre><code>{httpExample}</code></pre>
        <p>The <code>len(...)</code> guard matters: indexing <code>[0]</code> on a missing header list can fail during evaluation.</p>

        <h3>DNS: selected record types beneath a callback name</h3>
        <pre><code>{dnsExample}</code></pre>
        <p>Parentheses make the allowed query types one group and the hostname alternatives another. Both groups must match.</p>

        <h3>SMTP: mail from a trusted sender to an approved recipient</h3>
        <p>This only matches completed messages. It verifies the sender domain, requires at least one recipient, checks every recipient with a predicate, and inspects the subject safely.</p>
        <pre><code>{smtpExample}</code></pre>

        <h3>SMTP: authentication event with a useful identifier</h3>
        <pre><code>{authExample}</code></pre>
        <p>Username and password are populated on <code>auth</code> events. Intermediate <code>auth_step</code> events expose <code>smtp.Token</code> instead.</p>
      </section>

      <section class="guide-section" id="functions">
        <h2>Functions and collection predicates</h2>
        <p>Function suggestions come from the Expr built-ins available in this Knock build. The autocomplete menu is the authoritative list for the running version.</p>
        <ul>
          <li><code>len(value)</code> returns the length of a string, array, slice, or map.</li>
          <li><code>all(list, &#123;predicate&#125;)</code>, <code>any(...)</code>, <code>none(...)</code>, and <code>one(...)</code> test a list. In a predicate, <code>#</code> is the current item; <code>one</code> means exactly one item matches.</li>
          <li><code>filter(list, &#123;predicate&#125;)</code>, <code>find(list, &#123;predicate&#125;)</code>, and <code>count(list, &#123;predicate&#125;)</code> select, find, or count matching items.</li>
          <li>String helpers include <code>upper</code>, <code>lower</code>, <code>trim</code>, <code>split</code>, <code>hasPrefix</code>, and <code>hasSuffix</code>.</li>
          <li>Conversion and numeric helpers include <code>int</code>, <code>float</code>, <code>abs</code>, <code>ceil</code>, <code>floor</code>, <code>round</code>, <code>max</code>, <code>min</code>, and <code>sum</code>.</li>
        </ul>
        <p>For example, <code>all(smtp.To, &#123;# endsWith "@example.test"&#125;)</code> is true only when every recipient ends with that domain. Pair it with <code>len(smtp.To) &gt; 0</code> if an empty list should not count as a match; <code>all</code> returns true for an empty list.</p>
        <p>Expressions may use up to 8 KiB of text and four levels of nested collection predicates. Evaluation stops after 4096 predicate iterations. Functions that can expand output excessively, including <code>repeat</code>, <code>replace</code>, <code>join</code>, and <code>reduce</code>, are unavailable. The autocomplete menu lists supported functions.</p>
      </section>

      <section class="guide-section" id="responses">
        <h2>Custom responses</h2>
        <p>Leave <strong>Return a custom response</strong> off to log rule matches while using the listener’s normal reply. Turn it on to configure a response for the selected protocol.</p>
        <ul>
          <li><strong>HTTP:</strong> set a status, content type, headers, and body. The response is returned for a matching HTTP request.</li>
          <li><strong>DNS:</strong> choose an answer type and value. Optionally alternate between two answers of the same type for configured request counts; the sequence repeats and counts all matches to that rule. Response edits restart the sequence. DNS caches can retain an answer for its TTL. The answer is used when it applies to the query type; NXDOMAIN has no record value.</li>
          <li><strong>SMTP:</strong> configure the reply after captured message data or an SMTP command. Authentication events still use the listener’s successful AUTH behavior.</li>
        </ul>
        <p>Expression matching and response applicability are separate. For example, a DNS expression may match a TXT query while its configured A response cannot answer that TXT query.</p>
      </section>

      <section class="guide-section" id="troubleshooting">
        <h2>Troubleshooting</h2>
        <ul>
          <li><strong>Unknown field:</strong> check spelling, capitalization, and selected protocol. Field names follow the exact forms shown above, such as <code>req.Method</code> and <code>smtp.From</code>.</li>
          <li><strong>Expression must return Boolean:</strong> finish with a comparison, string test, membership test, or Boolean combination. A bare string or number is not a rule.</li>
          <li><strong>Index errors:</strong> check that a map value list is non-empty with <code>len(...)</code> before using <code>[0]</code>.</li>
          <li><strong>No body match:</strong> HTTP and SMTP payload capture is capped at 64 KiB. Check the relevant <code>Truncated</code> field.</li>
          <li><strong>Rule matches but reply does not change:</strong> confirm the custom response protocol and, for DNS, that its answer type can serve the query type. SMTP custom replies do not replace AUTH success behavior.</li>
          <li><strong>Unexpectedly broad matching:</strong> group mixed <code>&amp;&amp;</code> and <code>||</code> conditions with parentheses and test the expression with <strong>Validate</strong>.</li>
        </ul>
        <div class="guide-end"><button type="button" class="primary" on:click={onBack}>Return to rules</button></div>
      </section>
    </article>
  </div>
</section>
