package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
)

func (a *App) cmdRate(ctx context.Context, opts *globalOptions, args []string) error {
	fs := flag.NewFlagSet("rate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	origin := fs.String("from", "US", "2-letter caller ISO country code")
	currency := fs.String("currency", "USD", "3-letter display currency")
	pos, err := parseFlags(fs, opts, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return errors.New("usage: dialhard rate <ISO|E164> [--from US] [--currency USD]")
	}

	c, err := a.buildPublicClient(opts)
	if err != nil {
		return err
	}
	res, err := c.LookupCallingRate(ctx, pos[0], *origin, *currency)
	if err != nil {
		return err
	}
	if opts.JSON {
		return a.printJSON(res)
	}
	if !res.Supported {
		fmt.Fprintf(a.Stdout, "Unsupported destination: %s (%s)\n", sanitizeLine(res.Destination), sanitizeLine(res.Reason))
		return nil
	}
	fmt.Fprintf(a.Stdout, "%s (%s) — %s [%s, %s]\n",
		sanitizeLine(res.Country), sanitizeLine(res.DialCode), sanitizeLine(res.RateDisplay),
		sanitizeLine(res.RateType), sanitizeLine(res.Currency))
	if res.NumberType != "" {
		fmt.Fprintf(a.Stdout, "Number type: %s\n", sanitizeLine(res.NumberType))
	}
	if res.RateCalculatorURL != "" {
		fmt.Fprintf(a.Stdout, "Calculator:  %s\n", sanitizeLine(res.RateCalculatorURL))
	}
	return nil
}

func (a *App) cmdSupport(ctx context.Context, opts *globalOptions, args []string) error {
	pos, err := parseNoFlags(opts, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return errors.New("usage: dialhard support <country|ISO|+prefix>")
	}
	destination := strings.Join(pos, " ")
	c, err := a.buildPublicClient(opts)
	if err != nil {
		return err
	}
	res, err := c.CheckDestinationSupport(ctx, destination)
	if err != nil {
		return err
	}
	if opts.JSON {
		return a.printJSON(res)
	}
	if !res.Callable {
		fmt.Fprintf(a.Stdout, "Not callable: %s (%s)\n", sanitizeLine(res.Query), sanitizeLine(res.Reason))
		return nil
	}
	fmt.Fprintf(a.Stdout, "Callable: %s (%s, %s) — %s\n",
		sanitizeLine(deref(res.Country)), sanitizeLine(deref(res.ISOCode)),
		sanitizeLine(deref(res.DialCode)), sanitizeLine(res.RateDisplay))
	if len(res.MatchingCountries) > 1 {
		names := make([]string, 0, len(res.MatchingCountries))
		for _, m := range res.MatchingCountries {
			names = append(names, fmt.Sprintf("%s (%s)", sanitizeLine(m.Country), sanitizeLine(m.ISOCode)))
		}
		fmt.Fprintf(a.Stdout, "Also matches: %s\n", strings.Join(names, ", "))
	}
	return nil
}

func (a *App) cmdLink(ctx context.Context, opts *globalOptions, args []string) error {
	fs := flag.NewFlagSet("link", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	openNow := fs.Bool("open", false, "Open prefilled dialer URL in the default browser")
	pos, err := parseFlags(fs, opts, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return errors.New("usage: dialhard link <+E164> [--open]")
	}

	c, err := a.buildPublicClient(opts)
	if err != nil {
		return err
	}
	res, err := c.GetDialerLink(pos[0])
	if err != nil {
		return err
	}
	if *openNow && a.OpenBrowser != nil {
		if err := a.OpenBrowser(res.DialerURL); err != nil {
			return fmt.Errorf("open browser: %w", err)
		}
	}
	if opts.JSON {
		return a.printJSON(res)
	}
	fmt.Fprintln(a.Stdout, sanitizeLine(res.DialerURL))
	return nil
}

func (a *App) cmdKB(ctx context.Context, opts *globalOptions, args []string) error {
	fs := flag.NewFlagSet("kb", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	maxResults := fs.Int("max", 5, "Maximum snippets (1-10)")
	pos, err := parseFlags(fs, opts, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return errors.New("usage: dialhard kb <query> [--max 5]")
	}

	c, err := a.buildPublicClient(opts)
	if err != nil {
		return err
	}
	res, err := c.SearchKB(ctx, strings.Join(pos, " "), *maxResults)
	if err != nil {
		return err
	}
	if opts.JSON {
		return a.printJSON(res)
	}
	if res.ResultCount == 0 {
		fmt.Fprintf(a.Stdout, "No knowledge base snippets matched %q.\n", sanitizeLine(res.Query))
		return nil
	}
	for i := 0; i < res.ResultCount; i++ {
		src := ""
		if i < len(res.Sources) {
			src = sanitizeLine(res.Sources[i])
		}
		fmt.Fprintf(a.Stdout, "[%d] %s\n%s\n\n", i+1, src, sanitizeMultiline(res.Results[i]))
	}
	return nil
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
